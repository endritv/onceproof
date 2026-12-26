package laravelgo

import (
	"context"
	"log/slog"

	"github.com/endritv/onceproof/internal/crash"
	"go.laravel.com/queue"
)

// A job's worker logs the stack of every panic it recovers. Keep the retry
// warning, but omit the stack of the panic that onceproof caused on purpose.
func jobLogger(logger *slog.Logger, worker *crash.Worker) *slog.Logger {
	return slog.New(jobLog{logger.Handler(), worker})
}

type jobLog struct {
	slog.Handler
	worker *crash.Worker
}

var retryWarning = "the job failed and will be retried: " + (&queue.PanicError{Value: crash.Err}).Error()

func (h jobLog) Handle(ctx context.Context, record slog.Record) error {
	if record.Level != slog.LevelWarn || record.Message != retryWarning || !h.worker.State().Dead {
		return h.Handler.Handle(ctx, record)
	}

	short := slog.NewRecord(record.Time, record.Level, record.Message, record.PC)
	record.Attrs(func(attr slog.Attr) bool {
		if attr.Key != "stack" {
			short.AddAttrs(attr)
		}
		return true
	})

	return h.Handler.Handle(ctx, short)
}

func (h jobLog) WithAttrs(attrs []slog.Attr) slog.Handler {
	return jobLog{h.Handler.WithAttrs(attrs), h.worker}
}

func (h jobLog) WithGroup(name string) slog.Handler {
	return jobLog{h.Handler.WithGroup(name), h.worker}
}
