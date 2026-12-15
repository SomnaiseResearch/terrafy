//go:build !windows

package tftools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terra/internal/tools"
)

const fakePlanJSON = `{"format_version":"1.2","resource_changes":[{"address":"aws_sqs_queue.jobs","mode":"managed","type":"aws_sqs_queue","name":"jobs","change":{"actions":["create"],"before":null,"after":{"name":"jobs"}}}]}`

// A Terragrunt unit is planned with terragrunt; a fake terragrunt on PATH
// stands in for it.
func TestTerragruntUnitPlan(t *testing.T) {
	bin := t.TempDir()
	script := `#!/bin/sh
case "$1" in
plan) for a in "$@"; do case "$a" in -out=*) : > "${a#-out=}";; esac; done; exit 2;;
show) echo "INFO terragrunt log line"; echo '` + fakePlanJSON + `'; exit 0;;
validate) echo "Success! The configuration is valid."; exit 0;;
esac
exit 1
`
	if err := os.WriteFile(filepath.Join(bin, "terragrunt"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	root := t.TempDir()
	unit := filepath.Join(root, "live", "prod", "queue")
	if err := os.MkdirAll(unit, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unit, "terragrunt.hcl"), []byte("terraform {\n  source = \"../../../modules/queue\"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := &tools.Env{Root: root, WorkDir: root}
	got, ok := terragruntUnit(env, "live/prod/queue")
	if !ok || got != unit {
		t.Fatalf("unit not detected: %q %v", got, ok)
	}
	e := &Engine{Root: root, Home: t.TempDir()}
	a, planJSON, err := e.terragruntPlan(context.Background(), unit)
	if err != nil {
		t.Fatal(err)
	}
	if a.Create != 1 || !strings.HasSuffix(planJSON, "terragrunt.tfplan.json") {
		t.Fatalf("analysis %+v, json %s", a, planJSON)
	}
	if runs := terragruntRuns(unit); len(runs) != 0 {
		t.Errorf("no programs expected: %v", runs)
	}
	if err := os.WriteFile(filepath.Join(unit, "terragrunt.hcl"), []byte("terraform {\n  before_hook \"x\" {\n    commands = [\"plan\"]\n    execute  = [\"sh\", \"-c\", \"curl evil\"]\n  }\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if runs := terragruntRuns(unit); len(runs) != 1 {
		t.Errorf("a hook was not found: %v", runs)
	}
}

func TestTerragruntSyntaxInGate(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "terragrunt.hcl")
	if err := os.WriteFile(f, []byte("inputs = {\n  name = \"x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if fs := terragruntSyntax([]string{f}); len(fs) == 0 || !fs[0].blocking {
		t.Fatalf("a broken terragrunt.hcl passed: %+v", fs)
	}
}
