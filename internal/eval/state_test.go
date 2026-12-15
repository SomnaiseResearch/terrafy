package eval

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// movedBlockRE matches the moved and removed blocks of a solution: without
// them a refactor destroys what it should keep.
var movedBlockRE = regexp.MustCompile(`(?s)(moved|removed) \{.*?\n\}\n?`)

// TestStateTasks deploys the start files of every state task in the local
// sandbox and checks that the reference solution keeps every object while
// the same solution without its moved blocks destroys some. It needs Docker
// and runs only with TERRAFY_EVAL_STATE=1.
func TestStateTasks(t *testing.T) {
	if os.Getenv("TERRAFY_EVAL_STATE") == "" {
		t.Skip("set TERRAFY_EVAL_STATE=1 to deploy the start states in the local sandbox (needs Docker)")
	}
	tasks, err := LoadTasks(filepath.Join("..", "..", "evals", "tasks"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	bin, err := terraform.Detect(ctx, config.Defaults().Terraform.Binary)
	if err != nil || bin == nil {
		t.Skip("terraform not found")
	}
	home := os.Getenv("TERRAFY_HOME")
	if home == "" {
		home = t.TempDir()
	}
	shareProviderCache()
	runner := &terraform.Runner{Bin: bin, PluginCacheDir: filepath.Join(home, "cache", "plugins"), Timeout: 10 * time.Minute}
	sc := &StateChecker{Home: home, Runner: runner}
	for _, task := range tasks {
		if !task.State {
			continue
		}
		t.Run(task.ID, func(t *testing.T) {
			work := t.TempDir()
			st, err := sc.Build(ctx, task, work)
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			check := func(name string, files map[string]string) Checks {
				ws := filepath.Join(work, name)
				if err := WriteFiles(ws, task.Files); err != nil {
					t.Fatal(err)
				}
				// The solution replaces the start files it names.
				if err := WriteFiles(ws, files); err != nil {
					t.Fatal(err)
				}
				for _, p := range []string{filepath.Join(ws, "terraform.tfstate"), startStatePath(ws)} {
					if err := os.WriteFile(p, st, 0o644); err != nil {
						t.Fatal(err)
					}
				}
				c := Checks{Pass: true}
				sc.Check(ctx, task, ws, startStatePath(ws), &c)
				return c
			}
			if c := check("start", nil); c.State != DeployPass {
				t.Fatalf("the unchanged start files do not match their own state: %v", c.StateIssues)
			}
			if c := check("solution", task.Solution); c.State != DeployPass {
				t.Fatalf("the reference solution destroys objects: %v", c.StateIssues)
			}
			naive := map[string]string{}
			for name, src := range task.Solution {
				naive[name] = movedBlockRE.ReplaceAllString(src, "")
			}
			c := check("naive", naive)
			if c.State != DeployFail || !strings.Contains(strings.Join(c.StateIssues, "\n"), "destroyed") {
				t.Fatalf("the solution without moved and removed blocks passed the state check: %v", c.StateIssues)
			}
			t.Logf("without moved and removed blocks: %d issue(s), e.g. %s", len(c.StateIssues), c.StateIssues[0])
		})
	}
}
