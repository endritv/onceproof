package laravelgo_test

import "testing"

func TestExamples(t *testing.T) {
	t.Run("Job", checkJob)
	t.Run("Workflow", checkWorkflow)
}
