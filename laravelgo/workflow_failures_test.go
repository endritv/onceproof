package laravelgo

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/endritv/onceproof/internal/crash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/workflow"
)

// Laravel registers a type using a prototype. The replay engine validates the
// actual payload, whose configured name can be missing.
type namedCheckout struct {
	Name string
}

func (c namedCheckout) WorkflowName() string { return c.Name }

func (namedCheckout) Handle(run *workflow.Run) error {
	return run.Do("charge", func(ctx context.Context) error { return send(ctx, "POST", "/charges", "") })
}

func workflowApp(t *testing.T, store workflow.Store) *App {
	t.Helper()
	client := func(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
		opts := options()
		opts.Workflows = append(opts.Workflows, namedCheckout{Name: "checkout"})
		opts.WorkflowStore = store
		return laraveltest.New(t, opts, append(with, onDatabase, laraveltest.RefreshDatabase)...)
	}
	app, err := boot(t, client, workflows.recoverer)
	if err != nil {
		t.Fatal(err)
	}
	return app
}

func onlyWorkflowRun(t *testing.T, app *App) workflow.RunSummary {
	t.Helper()
	runs, err := workflow.Runs(app.Context(), workflow.Filter{})
	if err != nil || len(runs) != 1 {
		t.Fatalf("expected a single saved workflow, got %v, %v", runs, err)
	}
	return runs[0]
}

func TestWorkflowRejectsMissingInstanceName(t *testing.T) {
	app := workflowApp(t, workflow.NewMemoryStore())

	steps, err := drive(app, namedCheckout{}, crash.Point{})

	if steps != nil || err == nil || !strings.Contains(err.Error(), "empty WorkflowName") {
		t.Fatalf("got steps %v, error %v, want an invalid workflow name", steps, err)
	}
	saved := onlyWorkflowRun(t, app)
	if saved.Workflow != "checkout" || saved.Status != workflow.Pending {
		t.Errorf("expected checkout to remain pending, got %+v", saved)
	}
	app.HTTP.AssertNothingSent()
}

func TestWorkflowStopsOnCountConflict(t *testing.T) {
	for _, tc := range []struct {
		name, counter string
		wantStatus    workflow.Status
		requests      int
	}{
		{"before the workflow starts", "row in payments", workflow.Pending, 0},
		{"before the first step is saved", "POST " + api + "/first", workflow.Waiting, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := workflowApp(t, workflow.NewMemoryStore())
			app.Count(tc.counter, func() int { return 0 })

			steps, err := drive(app, scenario{Name: "two unsafe steps"}, crash.Point{})

			if steps != nil || err == nil || !strings.Contains(err.Error(), `Count("`+tc.counter+`") would hide`) {
				t.Fatalf("expected a conflict for %q, got %v, %v", tc.counter, steps, err)
			}
			app.HTTP.AssertSentCount(tc.requests)
			saved := onlyWorkflowRun(t, app)
			if saved.Status != tc.wantStatus {
				t.Errorf("workflow status %s, want %s", saved.Status, tc.wantStatus)
			}
			entries, err := workflow.From(app.Context()).Store().Entries(app.Context(), saved.ID)
			if err != nil || len(entries) != 0 {
				t.Errorf("an unverified step must not enter the journal, got %v, %v", entries, err)
			}
		})
	}
}

func TestWorkflowRejectsSwallowedCrash(t *testing.T) {
	app := workflowApp(t, workflow.NewMemoryStore())
	baseline := crash.NewWorker(workflows.recoverer)
	baseline.Start(nil)
	charge := "POST " + api + "/charges"
	baseline.Responded(charge)

	steps, err := drive(app, scenario{Name: "recovers"}, crash.Point{Turns: baseline.Turns()})

	if steps != nil || err == nil || !strings.Contains(err.Error(), "recovered from the simulated crash after the response to "+charge) {
		t.Fatalf("expected a swallowed crash at the charge, got %v, %v", steps, err)
	}
	app.HTTP.AssertSentCount(1)
	if saved := onlyWorkflowRun(t, app); saved.Status != workflow.Waiting {
		t.Errorf("the dead worker marked the workflow %s", saved.Status)
	}
}

type unavailableRunReader struct {
	workflow.Store
	err   error
	reads []workflow.RunID
}

func (s *unavailableRunReader) Find(_ context.Context, id workflow.RunID) (workflow.RunRecord, bool, error) {
	s.reads = append(s.reads, id)
	return workflow.RunRecord{}, false, s.err
}

func TestWorkflowReadFailureAfterCommit(t *testing.T) {
	store := &unavailableRunReader{Store: workflow.NewMemoryStore(), err: errors.New("read replica offline")}
	app := workflowApp(t, store)

	steps, err := drive(app, scenario{Name: "stable key"}, crash.Point{})

	if steps != nil || !errors.Is(err, store.err) {
		t.Fatalf("expected a read failure, got %v, %v", steps, err)
	}
	saved := onlyWorkflowRun(t, app)
	if saved.Status != workflow.Completed || len(store.reads) != 1 || store.reads[0] != saved.ID {
		t.Errorf("expected one lookup of completed run %s, got %v with status %s", saved.ID, store.reads, saved.Status)
	}
	app.HTTP.AssertSentCount(1)
}

type unavailableInbox struct {
	workflow.Store
	err          error
	attempts     int
	token, value string
}

func (s *unavailableInbox) Resume(_ context.Context, token, value string) (workflow.RunID, bool, error) {
	s.attempts++
	s.token, s.value = token, value
	return "", false, s.err
}

func TestWorkflowKeepsApprovalOnResumeFailure(t *testing.T) {
	store := &unavailableInbox{Store: workflow.NewMemoryStore(), err: errors.New("inbox offline")}
	app := workflowApp(t, store)
	app.Resume(approval, true)

	steps, err := drive(app, scenario{Name: "approval, then charge"}, crash.Point{})

	if steps != nil || !errors.Is(err, store.err) {
		t.Fatalf("expected a resume failure, got %v, %v", steps, err)
	}
	if store.attempts != 1 || store.token != string(approval) || store.value != "true" {
		t.Errorf("expected one approval of true, got %d submissions of %q to %q", store.attempts, store.value, store.token)
	}
	ctx := app.Context()
	run, waiting, err := workflow.WaitingFor(ctx, approval)
	if err != nil || !waiting {
		t.Fatalf("expected to still be waiting for approval, got %v, %v", waiting, err)
	}
	app.HTTP.AssertNothingSent()

	// Retry against the healthy store without submitting a second approval.
	if err := app.answer(ctx, store.Store, run.WaitingFor()); err != nil {
		t.Fatal(err)
	}
	if err := workflow.From(ctx).Advance(ctx, run.ID, nil); err != nil {
		t.Fatal(err)
	}

	if saved := onlyWorkflowRun(t, app); saved.ID != run.ID || saved.Status != workflow.Completed {
		t.Errorf("approval retry did not complete the original workflow: %+v", saved)
	}
	app.HTTP.AssertSentCount(1)
}
