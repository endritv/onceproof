package laravelgo

import (
	"fmt"
	"maps"

	"github.com/endritv/onceproof/internal/effects"
	"go.laravel.com/db"
)

// Emails and rows start with one of these in a report.
const (
	emailPrefix = "email "
	rowPrefix   = "row in "
)

// countEffects returns how often each effect has happened so far.
func (a *App) countEffects() (map[string]int, error) {
	var sent []effects.Request
	for _, r := range a.HTTP.Sent() {
		sent = append(sent, effects.Request{Method: r.Method, URL: r.URL, Header: r.Header, Body: r.Body})
	}
	counts, err := a.httpLog.Count(sent)
	if err != nil {
		return nil, err
	}
	a.countEmails(counts)
	if err := a.countRows(counts); err != nil {
		return nil, err
	}

	return counts, effects.AddCounts(counts, a.counts)
}

// engineTables get rows from the workflow engine itself, not from a step.
var engineTables = []string{"workflow_steps", "workflow_waits", "workflow_resumes", "workflow_attributes"}

// notice adds step to the unseen ones if nothing was counted since the last
// call. An empty step only starts counting.
func (a *App) notice(step string) error {
	counted, err := a.countEffects()
	if err != nil {
		return err
	}
	for _, table := range engineTables {
		delete(counted, rowPrefix+table)
	}
	if step != "" && maps.Equal(counted, a.counted) {
		a.unseen = append(a.unseen, step)
	}
	a.counted = counted

	return nil
}

// countEmails adds the sent and queued emails to counts. Strict checks count
// each attempt unless the application explicitly trusts email IDs.
func (a *App) countEmails(counts map[string]int) {
	emails := a.Mail.Emails()
	for _, queued := range a.Mail.QueuedEmails() {
		emails = append(emails, queued.Email)
	}
	seen := map[string]bool{}
	for _, email := range emails {
		if (!a.strict || a.trustEmailIDs) && email.ID != "" && seen[email.ID] {
			continue
		}
		seen[email.ID] = true
		counts[emailPrefix+email.MailableName]++
	}
}

// countRows adds the rows of every table in the default database to counts.
// Tables with one name in several PostgreSQL schemas count together.
func (a *App) countRows(counts map[string]int) error {
	ctx := a.Context()
	if !hasDatabase(ctx) {
		return nil
	}
	tables, err := db.From(ctx).Schema().Tables(ctx)
	if err != nil {
		return fmt.Errorf("listing the tables: %w", err)
	}
	for _, table := range tables {
		rows, err := db.Table(table.Schema + "." + table.Name).Count(ctx)
		if err != nil {
			return fmt.Errorf("counting the rows of %s: %w", table.Name, err)
		}
		counts[rowPrefix+table.Name] += rows
	}

	return nil
}
