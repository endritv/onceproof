package laravelgo

import (
	"context"
	"errors"
	"maps"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/httpclient"
	"go.laravel.com/laraveltest"
)

func TestCountEffectsWhileCursorHoldsTransaction(t *testing.T) {
	app, err := boot(t, newClient, workflows.recoverer)
	if err != nil {
		t.Fatal(err)
	}
	ctx := app.Context()
	if err := pay(ctx, "paid"); err != nil {
		t.Fatal(err)
	}
	if err := send(ctx, "POST", "/charges", "payment-1"); err != nil {
		t.Fatal(err)
	}

	// A cursor keeps the transaction's connection busy until iteration ends.
	var partial map[string]int
	var busy error
	for _, err := range db.Cursor[string](ctx, "select note from payments") {
		if err != nil {
			t.Fatal(err)
		}
		partial, busy = app.countEffects()
		break
	}
	counts, err := app.countEffects()

	if !errors.Is(busy, db.ErrCursorOpen) || !strings.HasPrefix(busy.Error(), "listing the tables:") {
		t.Fatalf("expected the table listing to preserve the cursor error, got %v", busy)
	}
	if partial != nil {
		t.Errorf("returned partial effects while the database was unavailable: %v", partial)
	}
	if err != nil || counts["row in payments"] != 1 || counts["POST "+api+"/charges"] != 1 {
		t.Errorf("after closing cursor got %v, %v, want one payment row and one charge", counts, err)
	}
}

func TestNoticeKeepsLastSnapshotWhenTableIsRenamed(t *testing.T) {
	var rename bool
	client := func(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
		opts := options()
		// Run the migration after SQLite returns the table list, before the
		// first count. The listener runs synchronously after rows close.
		opts.QueryListener = func(ctx context.Context, query db.ExecutedQuery) {
			if rename && strings.Contains(query.SQL, "pragma_table_list") {
				rename = false
				if _, err := db.Exec(ctx, "alter table payments rename to settled"); err != nil {
					t.Fatal(err)
				}
			}
		}
		sqlite := laraveltest.Env(map[string]string{"DATABASE_URL": "sqlite::memory:"})
		return laraveltest.New(t, opts, append(with, sqlite, laraveltest.RefreshDatabase)...)
	}
	app, err := boot(t, client, workflows.recoverer)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.notice(""); err != nil {
		t.Fatal(err)
	}
	before := maps.Clone(app.counted)
	if err := pay(app.Context(), "paid"); err != nil {
		t.Fatal(err)
	}

	rename = true
	err = app.notice("record payment")

	if _, ok := errors.AsType[*db.QueryError](err); !ok || !strings.HasPrefix(err.Error(), "counting the rows of payments:") {
		t.Fatalf("expected a payments count error wrapping the database error, got %v", err)
	}
	if !maps.Equal(app.counted, before) || len(app.unseen) != 0 {
		t.Errorf("failed snapshot changed the last good counts %v to %v or marked work unseen: %v", before, app.counted, app.unseen)
	}
	if err := app.notice("record payment"); err != nil || app.counted["row in settled"] != 1 {
		t.Errorf("after retry got %v, %v, want the payment in the renamed table", app.counted, err)
	}
}

func TestCountEffectsScopesKeyChecksToProvider(t *testing.T) {
	app, err := boot(t, newClient, queuedJobs.recoverer)
	if err != nil {
		t.Fatal(err)
	}
	app.CheckKeys()
	app.IgnoreKeys("legacy.test")
	charge := func(host string, amount int) {
		t.Helper()
		_, err := httpclient.JSON(map[string]int{"amount": amount}).Header("Idempotency-Key", "order-1").
			Post(app.Context(), "https://"+host+"/charges")
		if err != nil {
			t.Fatal(err)
		}
	}
	charge("legacy.test", 100)
	charge("legacy.test", 200)
	charge("pay.test", 100)
	charge("pay.test", 100)

	counts, err := app.countEffects()
	charge("pay.test", 200)
	conflict, changed := app.countEffects()

	app.HTTP.AssertSentCount(5)
	if err != nil || counts["POST https://legacy.test/charges"] != 2 || counts["POST https://pay.test/charges"] != 1 {
		t.Errorf("got %v, %v, want two legacy charges and one deduplicated charge", counts, err)
	}
	const want = "POST https://pay.test/charges reused an Idempotency-Key with a different request body"
	if conflict != nil || changed == nil || changed.Error() != want {
		t.Errorf("got %v, %v after a changed payload, want no counts and %q", conflict, changed, want)
	}
}

func TestStrictEmailIDsAcrossSentAndQueuedReceipts(t *testing.T) {
	for _, test := range []struct {
		name  string
		trust bool
		want  int
	}{
		{"count every attempt", false, 4},
		{"deduplicate only nonempty IDs", true, 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, err := boot(t, newClient, workflows.recoverer)
			if err != nil {
				t.Fatal(err)
			}
			app.strict = true
			if test.trust {
				app.TrustEmailIDs()
			}
			ctx := app.Context()
			for _, id := range []string{"receipt-1", ""} {
				email, err := customer.Render(ctx, receipt{})
				if err != nil {
					t.Fatal(err)
				}
				email.ID = id
				if err := customer.SendEmail(ctx, email); err != nil {
					t.Fatal(err)
				}
				if err := customer.QueueEmail(ctx, email); err != nil {
					t.Fatal(err)
				}
			}

			counts, err := app.countEffects()

			if sent, queued := len(app.Mail.Emails()), len(app.Mail.QueuedEmails()); sent != 2 || queued != 2 {
				t.Errorf("got %d sent and %d queued, want two each", sent, queued)
			}
			if err != nil || counts["email laravelgo.receipt"] != test.want {
				t.Errorf("got %v, %v, want %d receipts", counts, err, test.want)
			}
		})
	}
}
