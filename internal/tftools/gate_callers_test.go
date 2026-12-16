package tftools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// TestGateChecksCallers: a change to a child module is checked in the
// root modules that use it. A removed output that one environment reads
// blocks there; an argument change shows as an update in the other.
func TestGateChecksCallers(t *testing.T) {
	bin, err := terraform.Detect(context.Background(), "terraform")
	if err != nil {
		t.Skip("terraform not installed")
	}
	var major, minor int
	if _, err := fmt.Sscanf(bin.Version, "%d.%d", &major, &minor); err != nil || major < 1 || (major == 1 && minor < 11) {
		t.Skip("needs terraform 1.11 or later")
	}
	root := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(root))
	write := func(rel, src string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	module := func(size string, withOutput bool) string {
		src := "variable \"name\" {\n  type        = string\n  description = \"Name\"\n}\n\nresource \"terraform_data\" \"queue\" {\n  input = \"${var.name}-" + size + "\"\n}\n"
		if withOutput {
			src += "\noutput \"id\" {\n  description = \"ID\"\n  value       = terraform_data.queue.id\n}\n"
		}
		return src
	}
	write("modules/queue/main.tf", module("small", true))
	write("envs/prod/main.tf", "module \"queue\" {\n  source = \"../../modules/queue\"\n  name   = \"prod\"\n}\n\noutput \"queue_id\" {\n  value = module.queue.id\n}\n")
	write("envs/stage/main.tf", "module \"queue\" {\n  source = \"../../modules/queue\"\n  name   = \"stage\"\n}\n")
	cfg := config.Defaults()
	cfg.Gate.Security = false
	cfg.Gate.Lint = false
	e := NewEngine(root, t.TempDir(), cfg, bin)
	cp := tools.NewCheckpoints()
	cp.BeginTurn()
	cp.SnapshotTree(root)
	write("modules/queue/main.tf", module("large", false))
	env := &tools.Env{Root: root, WorkDir: root, Files: tools.NewFileTracker(), Checkpoints: cp}
	text, ok := (&Gate{E: e, Env: env}).Check(context.Background(), []string{filepath.Join(root, "modules/queue/main.tf")}, nil)
	if ok {
		t.Errorf("a removed output that envs/prod reads passed:\n%s", text)
	}
	prod := section(text, "Root module envs/prod")
	if !strings.Contains(prod, "MUST FIX: validate: envs/prod/main.tf:7: Unsupported attribute") {
		t.Errorf("envs/prod does not report the missing output:\n%s", text)
	}
	stage := section(text, "Root module envs/stage")
	if !strings.Contains(stage, "update module.queue.terraform_data.queue (input)") {
		t.Errorf("envs/stage does not show the update:\n%s", text)
	}
}

// section is the part of a gate report from header to the next root
// module header.
func section(text, header string) string {
	i := strings.Index(text, header)
	if i < 0 {
		return ""
	}
	rest := text[i+len(header):]
	if j := strings.Index(rest, "Root module "); j >= 0 {
		rest = rest[:j]
	}
	return rest
}

// TestGateChecksStateReaders: removing an output another root module
// reads through terraform_remote_state blocks; a new output it reads asks
// for the apply order.
func TestGateChecksStateReaders(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(root))
	write := func(rel, src string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	network := func(outputs ...string) string {
		src := "resource \"terraform_data\" \"vpc\" {\n  input = \"vpc\"\n}\n"
		for _, o := range outputs {
			src += "\noutput \"" + o + "\" {\n  value = terraform_data.vpc.id\n}\n"
		}
		return src
	}
	write("network/main.tf", network("vpc_id"))
	write("app/main.tf", "data \"terraform_remote_state\" \"network\" {\n  backend = \"local\"\n  config = {\n    path = \"../network/terraform.tfstate\"\n  }\n}\n\nresource \"terraform_data\" \"app\" {\n  input = [data.terraform_remote_state.network.outputs.vpc_id, data.terraform_remote_state.network.outputs.subnet_ids]\n}\n")
	cfg := config.Defaults()
	e := NewEngine(root, t.TempDir(), cfg, nil)
	cp := tools.NewCheckpoints()
	cp.BeginTurn()
	cp.SnapshotTree(root)
	write("network/main.tf", network("subnet_ids"))
	env := &tools.Env{Root: root, WorkDir: root, Checkpoints: cp}
	text, ok := (&Gate{E: e, Env: env}).checkStateReaders([]string{filepath.Join(root, "network")})
	if ok || !strings.Contains(text, `MUST FIX: app reads output "vpc_id" of network through data.terraform_remote_state.network; this change removes it`) {
		t.Errorf("removed output:\n%s", text)
	}
	if !strings.Contains(text, `note: app reads the new output "subnet_ids" of network through data.terraform_remote_state.network: apply network first, then app`) {
		t.Errorf("apply order:\n%s", text)
	}
}
