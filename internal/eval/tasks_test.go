package eval

import (
	"context"
	"os"
	"testing"

	"github.com/SomnaiseResearch/terra/internal/policy"
	"github.com/SomnaiseResearch/terra/internal/terraform"
)

// TestTaskIntentsHaveTeeth checks every task: its intent accepts the
// reference solution and rejects the starting state. With
// TERRAFY_EVAL_VALIDATE=1 the solutions must also pass terraform validate
// (downloads providers).
func TestTaskIntentsHaveTeeth(t *testing.T) {
	tasks, err := LoadTasks("../../evals/tasks")
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) == 0 {
		t.Fatal("no tasks")
	}
	var runner *terraform.Runner
	if os.Getenv("TERRAFY_EVAL_VALIDATE") == "1" {
		bin, err := terraform.Detect(context.Background(), "")
		if err != nil {
			t.Fatal(err)
		}
		home := os.Getenv("TERRAFY_HOME")
		if home == "" {
			h, _ := os.UserHomeDir()
			home = h + "/.terrafy"
		}
		runner = &terraform.Runner{Bin: bin, PluginCacheDir: home + "/cache/plugins"}
	}
	for _, task := range tasks {
		t.Run(task.ID, func(t *testing.T) {
			if task.Intent == "" || len(task.Solution) == 0 || task.Prompt == "" {
				t.Fatal("task needs prompt, intent and solution")
			}
			start := t.TempDir()
			if err := WriteFiles(start, task.Files); err != nil {
				t.Fatal(err)
			}
			in, err := policy.FromConfig(start)
			if err != nil {
				t.Fatal(err)
			}
			deny, err := policy.EvalDeny(context.Background(), in, evalLib, task.Intent)
			if err != nil {
				t.Fatal(err)
			}
			if len(deny) == 0 && task.MinTests == 0 {
				t.Errorf("intent passes on the starting state")
			}
			sol := t.TempDir()
			if err := WriteFiles(sol, task.Files); err != nil {
				t.Fatal(err)
			}
			if err := WriteFiles(sol, task.Solution); err != nil {
				t.Fatal(err)
			}
			c := Check(context.Background(), task, sol, runner)
			intentOK := c.Intent
			if task.MinTests > 0 && runner == nil {
				// Tests run only with terraform; check the static intent alone.
				in, _ := policy.FromConfig(sol)
				deny, _ := policy.EvalDeny(context.Background(), in, evalLib, task.Intent)
				intentOK = len(deny) == 0
			}
			if !c.Syntax || !intentOK {
				t.Errorf("solution fails: syntax %v %v, intent %v", c.Syntax, c.SyntaxErrors, c.IntentFailures)
			}
			if !c.Secure {
				t.Errorf("solution has high findings: %v", c.HighFindings)
			}
			if runner != nil && !c.Validate {
				t.Errorf("solution does not validate: %v", c.ValidateErrors)
			}
		})
	}
}
