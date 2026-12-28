//go:build unix

package laravelgo

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/endritv/onceproof/internal/probe"

	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/httpclient"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
	"go.laravel.com/workflow"
)

// killStore kills its own process where crashStore only pretends to.
type killStore struct {
	workflow.Store
	kill bool
}

func killProcess() {
	_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
	select {}
}

// Claim takes a short lease, because a killed worker never gives its lease up
// and leases use the real clock.
func (s killStore) Claim(ctx context.Context, id workflow.RunID, _ time.Duration) (workflow.Claim, error) {
	return s.Store.Claim(ctx, id, time.Second)
}

func (s killStore) Record(ctx context.Context, id workflow.RunID, lease workflow.Lease, entry workflow.Entry) error {
	if s.kill && entry.Status == workflow.Completed {
		killProcess()
	}

	return s.Store.Record(ctx, id, lease, entry)
}

// killDriver is Laravel's database queue, but kills its own process where a
// delivery only pretends to.
type killDriver struct {
	*queue.DatabaseDriver
	kill bool
}

type killReserved struct{ queue.Reserved }

func (killReserved) Delete(context.Context) (bool, error) {
	killProcess()
	return false, nil
}

func (d killDriver) Reserve(ctx context.Context, queues []string) (queue.Reserved, error) {
	job, err := d.DatabaseDriver.Reserve(ctx, queues)
	if d.kill && job != nil {
		job = killReserved{job}
	}

	return job, err
}

func work(client *laraveltest.Client) error {
	ctx := client.Context()
	worker, err := queue.From(ctx).Worker("jobs")
	if err != nil {
		return err
	}
	job, err := worker.Reserve(ctx, []string{"default"})
	if err != nil || job == nil {
		return errors.Join(errors.New("there is no job"), err)
	}
	_, err = worker.Process(ctx, job)

	return err
}

// TestKilledWorker checks that the simulated crash is honest: a worker that
// is really killed repeats the same requests.
func TestKilledWorker(t *testing.T) {
	for _, test := range []struct {
		scenario, kill string
		// requests is how many arrive, and charges how many of them have
		// a key of their own.
		requests, charges int
	}{
		{"no key", "after the step", 2, 2},
		{"stable key", "after the step", 2, 1},
		{"guarded", "after the response", 2, 2},
		{"guarded, with a key", "after the response", 2, 1},
		{"guarded in a transaction", "after the response", 2, 2},
		{"guarded in a transaction, with a key", "after the response", 2, 1},
		{"job: no key", "after the job", 2, 2},
		{"job: stable key", "after the job", 2, 1},
		{"job: one try", "after the job", 1, 1},
		{"job: guarded", "after the response", 2, 2},
		{"job: lost reply", "after the response", 3, 1},
		{"job: guarded, with a key", "after the response", 2, 1},
		{"job: guarded in a transaction", "after the response", 2, 2},
	} {
		t.Run(test.scenario, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var requests int
			charges := map[string]bool{}
			server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				requests++
				key := r.Header.Get("Idempotency-Key")
				if key == "" {
					key = time.Now().String()
				}
				charges[key] = true
				if test.scenario == "job: lost reply" && requests == 1 {
					// Commit the charge, then close the connection without a response.
					// The in-process retry succeeds before the worker is killed.
					panic(http.ErrAbortHandler)
				}
			}))
			defer server.Close()

			file := filepath.Join(t.TempDir(), "app.sqlite")
			work := func(kill string) (string, error) {
				return probe.Process(t, time.Minute, "^TestWorkerProcess$", []string{
					"ONCEPROOF_DB=" + file, "ONCEPROOF_API=" + server.URL,
					"ONCEPROOF_SCENARIO=" + test.scenario, "ONCEPROOF_KILL=" + kill,
				})
			}
			out, err := work(test.kill)
			exit, ok := errors.AsType[*exec.ExitError](err)
			if !ok || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatalf("the first worker wasn't killed: %v\n%s", err, out)
			}
			if out, err := work(""); err != nil || !strings.Contains(out, "--- PASS: TestWorkerProcess") {
				t.Fatalf("the second worker failed: %v\n%s", err, out)
			}

			mu.Lock()
			defer mu.Unlock()
			if requests != test.requests || len(charges) != test.charges {
				t.Errorf("got %d requests and %d charges, want %d and %d", requests, len(charges), test.requests, test.charges)
			}
		})
	}
}

// TestWorkerProcess is a worker that TestKilledWorker starts, not a test.
func TestWorkerProcess(t *testing.T) {
	file := os.Getenv("ONCEPROOF_DB")
	if file == "" {
		t.Skip("only runs as a child of TestKilledWorker")
	}
	kill := os.Getenv("ONCEPROOF_KILL") != ""
	name, isJob := strings.CutPrefix(os.Getenv("ONCEPROOF_SCENARIO"), "job: ")

	url := "sqlite://" + file
	conn, err := db.Open(db.Config{URL: url}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	withStore := options()
	withStore.WorkflowStore = killStore{workflow.NewDatabaseStore(conn), os.Getenv("ONCEPROOF_KILL") == "after the step"}
	withStore.HTTP = func(client *httpclient.Client) *httpclient.Client {
		return client.AfterResponse(func(*httpclient.Response) {
			if os.Getenv("ONCEPROOF_KILL") == "after the response" {
				killProcess()
			}
		})
	}
	withStore.QueueConnections = map[string]queue.Connection{"jobs": {Driver: killDriver{queue.NewDatabaseDriver(conn, "jobs"), os.Getenv("ONCEPROOF_KILL") == "after the job"}}}
	client := laraveltest.New(t, withStore, laraveltest.Env(map[string]string{"DATABASE_URL": url, "QUEUE_CONNECTION": "jobs"}))
	ctx := client.Context()
	workflows := workflow.From(ctx)

	if kill {
		for _, migration := range options().Migrations {
			if err := migration.Run(ctx); err != nil {
				t.Fatal(err)
			}
		}
		if isJob {
			if _, err := queue.Dispatch(ctx, task{Name: name}); err != nil {
				t.Fatal(err)
			}
			t.Fatalf("the worker survived: %v", work(client))
		}
		id, err := workflows.Save(ctx, scenario{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		t.Fatalf("the worker survived: %v", workflows.Advance(ctx, id, nil))
	}

	if isJob {
		// The dead worker's reservation has to lapse first.
		if err := work(client.Travel(2 * queue.Lease)); err != nil {
			t.Fatal(err)
		}
		return
	}
	runs, err := workflow.Runs(ctx, workflow.Filter{})
	if err != nil || len(runs) != 1 {
		t.Fatalf("got %d runs and the error %v, want 1 run", len(runs), err)
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if err := workflows.Advance(ctx, runs[0].ID, nil); err != nil {
			t.Fatal(err)
		}
		if info, _, err := workflow.Find(ctx, runs[0].ID); err != nil {
			t.Fatal(err)
		} else if info.Status == workflow.Completed {
			return
		}
	}
	t.Fatal("the second worker never finished the run")
}
