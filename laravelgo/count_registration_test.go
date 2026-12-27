package laravelgo

import (
	"os"
	"strings"
	"testing"
)

func TestCountRegistration(t *testing.T) {
	if mode := os.Getenv("ONCEPROOF_APP_COUNTER"); mode != "" {
		check := Job
		switch mode {
		case "StrictJob":
			check = StrictJob
		case "Workflow":
			check = Workflow
		case "StrictWorkflow":
			check = StrictWorkflow
		}
		check(t, newClient, func(app *App) any {
			app.Count("receipt", func() int { return len(app.Mail.Emails()) })
			switch mode {
			case "nil":
				app.Count("audit", nil)
			case "blank":
				app.Count(" \t", func() int { return 0 })
			default:
				app.Count("receipt", func() int { return 0 })
			}
			t.Log("setup continued")
			if strings.HasSuffix(mode, "Workflow") {
				return scenario{Name: "unsafe email"}
			}
			return task{Name: "stable key"}
		})
		return
	}

	for _, mode := range []string{"Job", "StrictJob", "Workflow", "StrictWorkflow", "nil", "blank"} {
		t.Run(mode, func(t *testing.T) {
			want := `Count("receipt") was registered twice`
			switch mode {
			case "nil":
				want = `Count("audit") needs a callback`
			case "blank":
				want = "Count needs a nonblank name"
			}

			out, err := runProbe(t, "^TestCountRegistration$", "ONCEPROOF_APP_COUNTER="+mode)

			if err == nil || !strings.Contains(out, "--- FAIL: TestCountRegistration/normal_run") ||
				!strings.Contains(out, "onceproof: "+want) || strings.Contains(out, "setup continued") ||
				strings.Contains(out, "panic:") || strings.Contains(out, "SKIP") {
				t.Fatalf("want setup failure %q, got %v\n%s", want, err, out)
			}
		})
	}
}
