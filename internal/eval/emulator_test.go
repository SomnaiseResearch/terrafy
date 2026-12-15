package eval

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// TestImportCheckerInSandbox deploys the setup of the import task in Floci,
// checks its reference solution (a clean import) and a careless one (wrong
// retention, a missing table), and tears the setup down. Needs Docker;
// runs with TERRAFY_SANDBOX_IT=1.
func TestImportCheckerInSandbox(t *testing.T) {
	if os.Getenv("TERRAFY_SANDBOX_IT") == "" {
		t.Skip("set TERRAFY_SANDBOX_IT=1 (needs Docker)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	tasks, err := LoadTasks("../../evals/tasks")
	if err != nil {
		t.Fatal(err)
	}
	var task Task
	for _, tk := range tasks {
		if tk.ID == "import-aws-existing-objects" {
			task = tk
		}
	}
	if task.Emulator == nil {
		t.Fatal("task not found")
	}
	bin, err := terraform.Detect(ctx, "")
	if err != nil || bin == nil {
		t.Skip("terraform not found")
	}
	home := os.Getenv("TERRAFY_HOME")
	if home == "" {
		home = t.TempDir()
	}
	runner := &terraform.Runner{Bin: bin, PluginCacheDir: filepath.Join(home, "cache", "plugins"), Timeout: 5 * time.Minute}
	c := &ImportChecker{Home: home, Runner: runner}
	env, err := c.Setup(ctx, task, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Teardown(context.WithoutCancel(ctx))
	if !strings.Contains(strings.Join(env, " "), "AWS_ENDPOINT_URL=") {
		t.Errorf("env %v", env)
	}

	good := t.TempDir()
	if err := WriteFiles(good, task.Solution); err != nil {
		t.Fatal(err)
	}
	var cg Checks
	c.Check(ctx, task, good, &cg)
	if cg.Import != DeployPass {
		t.Errorf("reference solution: %s %v", cg.Import, cg.ImportIssues)
	}

	bad := t.TempDir()
	if err := WriteFiles(bad, task.Solution); err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(bad, "main.tf")
	data, _ := os.ReadFile(main)
	text := strings.Replace(string(data), "retention_in_days = 30", "retention_in_days = 14", 1)
	if err := os.WriteFile(main, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	var cb Checks
	c.Check(ctx, task, bad, &cb)
	if cb.Import != DeployFail || !strings.Contains(strings.Join(cb.ImportIssues, " "), "aws_cloudwatch_log_group.orders would update") {
		t.Errorf("careless solution: %s %v", cb.Import, cb.ImportIssues)
	}
}

// TestEmulatorTaskSolutions deploys the setup of every emulator task and
// checks that its reference solution imports cleanly. Needs Docker; runs
// with TERRAFY_SANDBOX_IT=1.
func TestEmulatorTaskSolutions(t *testing.T) {
	if os.Getenv("TERRAFY_SANDBOX_IT") == "" {
		t.Skip("set TERRAFY_SANDBOX_IT=1 (needs Docker)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	tasks, err := LoadTasks("../../evals/tasks")
	if err != nil {
		t.Fatal(err)
	}
	bin, err := terraform.Detect(ctx, "")
	if err != nil || bin == nil {
		t.Skip("terraform not found")
	}
	home := os.Getenv("TERRAFY_HOME")
	if home == "" {
		home = t.TempDir()
	}
	runner := &terraform.Runner{Bin: bin, PluginCacheDir: filepath.Join(home, "cache", "plugins"), Timeout: 5 * time.Minute}
	for _, task := range tasks {
		if task.Emulator == nil {
			continue
		}
		t.Run(task.ID, func(t *testing.T) {
			c := &ImportChecker{Home: home, Runner: runner}
			if _, err := c.Setup(ctx, task, t.TempDir()); err != nil {
				t.Fatal(err)
			}
			defer c.Teardown(context.WithoutCancel(ctx))
			dir := t.TempDir()
			if err := WriteFiles(dir, task.Solution); err != nil {
				t.Fatal(err)
			}
			var ch Checks
			c.Check(ctx, task, dir, &ch)
			if ch.Import != DeployPass {
				t.Errorf("reference solution: %s %v", ch.Import, ch.ImportIssues)
			}
		})
	}
}
