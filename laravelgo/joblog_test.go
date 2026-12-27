package laravelgo

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/endritv/onceproof/internal/crash"
	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"
)

func TestJobLogsRetryWithoutSimulatedStack(t *testing.T) {
	var logs bytes.Buffer
	newClient := func(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
		options := laravel.Options{
			Jobs:   []any{task{}},
			Logger: slog.New(slog.NewTextHandler(&logs, nil)).With("service", "checkout"),
		}
		return laraveltest.New(t, options, append(with, laraveltest.Env(map[string]string{"DATABASE_URL": ""}))...)
	}
	Job(t, newClient, func(*App) any { return task{Name: "stable key"} })
	got := logs.String()
	for _, want := range []string{"level=WARN", retryWarning, "attempt=1", "service=checkout"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, "stack=") {
		t.Error("the simulated panic printed its stack")
	}
}

func TestJobKeepsOtherStacks(t *testing.T) {
	var logs bytes.Buffer
	worker := crash.NewWorker(queuedJobs.recoverer)
	logger := jobLogger(slog.New(slog.NewTextHandler(&logs, nil)), worker).
		WithGroup("app").With("service", "checkout")
	logger.Warn(retryWarning, "stack", "before")
	worker.Kill()
	logger.Warn(retryWarning, "stack", "simulated")
	logger.Warn("the job failed and will be retried: queue: the job panicked: bad data", "stack", "application")
	logger.Error(retryWarning, "stack", "error")
	got := logs.String()
	for _, want := range []string{"app.service=checkout", "app.stack=before", "app.stack=application", "app.stack=error"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, "app.stack=simulated") {
		t.Error("the simulated panic printed its stack")
	}
}
