package tftools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

const unencryptedDB = `resource "aws_db_instance" "main" {
  engine         = "postgres"
  instance_class = "db.t4g.micro"
}
`

// A dogfood run raised a module version in a file that also declared an
// unencrypted, deployed database; the gate made the agent encrypt it,
// which replaces the database. Findings the module had when the turn
// began are notes, also in files the turn edited.
func TestGateLeavesFindingsTheTurnFoundAlone(t *testing.T) {
	dir := t.TempDir()
	write := func(src string) {
		if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(unencryptedDB)
	cfg := config.Defaults()
	cfg.Gate.Validate = false
	cfg.Gate.Lint = false
	cfg.Gate.Security = true
	cfg.Gate.Scanners = []string{"policy"}
	cfg.Gate.MockPlan = "off"
	e := NewEngine(dir, t.TempDir(), cfg, nil)
	cp := tools.NewCheckpoints()
	cp.BeginTurn()
	cp.SnapshotTree(dir)
	g := &Gate{E: e, Env: &tools.Env{Root: dir, WorkDir: dir, Files: tools.NewFileTracker(), Checkpoints: cp}}

	write(unencryptedDB + "\nlocals {\n  team = \"core\"\n}\n")
	text, ok := g.CheckModule(context.Background(), dir, []string{filepath.Join(dir, "main.tf")}, nil)
	if !ok || !strings.Contains(text, "EXISTED before this turn") || !strings.Contains(text, "aws_db_instance.main") {
		t.Fatalf("a finding the turn found blocked, or went unmentioned: ok=%v\n%s", ok, text)
	}

	write(unencryptedDB + "\nresource \"aws_db_instance\" \"replica\" {\n  engine         = \"postgres\"\n  instance_class = \"db.t4g.micro\"\n}\n")
	text, ok = g.CheckModule(context.Background(), dir, []string{filepath.Join(dir, "main.tf")}, nil)
	if ok {
		t.Fatalf("a database the turn added without encryption passed:\n%s", text)
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "aws_db_instance.replica") && strings.Contains(line, "EXISTED") {
			t.Errorf("the new database counts as found: %s", line)
		}
		if strings.Contains(line, "aws_db_instance.main") && strings.Contains(line, "TFY-AWS-005") && !strings.Contains(line, "EXISTED") {
			t.Errorf("the old database counts as new: %s", line)
		}
	}
}

// TestGateDestroyRisksTheTurnFound plans against a state recorded in the
// sandbox (three SQS queues) without credentials: a replacement the code
// already planned when the turn began is reported, not blamed on the
// change; one the change adds blocks. It needs terraform and the AWS
// provider: TERRAFY_OFFLINE_PLAN_TEST=1 (TERRAFY_HOME selects the plugin
// cache).
func TestGateDestroyRisksTheTurnFound(t *testing.T) {
	if os.Getenv("TERRAFY_OFFLINE_PLAN_TEST") == "" {
		t.Skip("set TERRAFY_OFFLINE_PLAN_TEST=1 (downloads the AWS provider unless it is cached)")
	}
	src, err := os.ReadFile("../terraform/testdata/offline/main.tf")
	if err != nil {
		t.Fatal(err)
	}
	state, err := os.ReadFile("../terraform/testdata/offline/terraform.tfstate")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(s string) {
		if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Before the turn the code already renames one queue: an unapplied
	// change, which replaces worker[2].
	start := strings.Replace(string(src), `"notify"]`, `"notify2"]`, 1)
	write(start)
	if err := os.WriteFile(filepath.Join(dir, "terraform.tfstate"), state, 0o600); err != nil {
		t.Fatal(err)
	}
	home := os.Getenv("TERRAFY_HOME")
	if home == "" {
		home = t.TempDir()
	}
	cfg := config.Defaults()
	cfg.Gate.Validate = false
	cfg.Gate.Lint = false
	cfg.Gate.Security = false
	cfg.Gate.MockPlan = "off"
	cfg.Terraform.PluginCacheDir = filepath.Join(home, "cache", "plugins")
	bin, err := terraform.Detect(context.Background(), "")
	if err != nil || bin == nil {
		t.Skip("terraform not found")
	}
	e := NewEngine(dir, home, cfg, bin)
	cp := tools.NewCheckpoints()
	cp.BeginTurn()
	cp.SnapshotTree(dir)
	g := &Gate{E: e, Env: &tools.Env{Root: dir, WorkDir: dir, Files: tools.NewFileTracker(), Checkpoints: cp}}
	files := []string{filepath.Join(dir, "main.tf")}

	// The turn changes a setting in place: the replacement is the old one.
	harmless := strings.Replace(start, "  name  = \"atlas-${var.queues[count.index]}\"", "  name  = \"atlas-${var.queues[count.index]}\"\n  visibility_timeout_seconds = 60", 1)
	write(harmless)
	text, ok := g.CheckModule(context.Background(), dir, files, nil)
	if !ok || !strings.Contains(text, "aws_sqs_queue.worker[2]") || !strings.Contains(text, "A plan of the module as the turn found it does the same") {
		t.Fatalf("the replacement the turn found blocked, or went unmentioned: ok=%v\n%s", ok, text)
	}

	// The turn renames all queues: worker[0] and worker[1] are its own.
	write(strings.Replace(harmless, `"atlas-${`, `"atlas-v2-${`, 1))
	text, ok = g.CheckModule(context.Background(), dir, files, nil)
	if ok {
		t.Fatalf("replacements the change adds passed:\n%s", text)
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "aws_sqs_queue.worker[0]") && strings.Contains(line, "as the turn found it") {
			t.Errorf("a replacement of this change counts as found: %s", line)
		}
	}
}

// TestGateDestroyRisksInCallers changes a shared module the way the agent
// would for a task in another environment: the root module that uses it
// has deployed queues (a state recorded in the sandbox, moved below the
// module call), and renaming them there replaces them. Opt-in like
// TestGateDestroyRisksTheTurnFound.
func TestGateDestroyRisksInCallers(t *testing.T) {
	if os.Getenv("TERRAFY_OFFLINE_PLAN_TEST") == "" {
		t.Skip("set TERRAFY_OFFLINE_PLAN_TEST=1 (downloads the AWS provider unless it is cached)")
	}
	src, err := os.ReadFile("../terraform/testdata/offline/main.tf")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../terraform/testdata/offline/terraform.tfstate")
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]any
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	for _, r := range state["resources"].([]any) {
		r.(map[string]any)["module"] = "module.q"
	}
	moved, _ := json.Marshal(state)
	module := string(src)
	module = module[strings.Index(module, "variable \"queues\""):]
	root := t.TempDir()
	write := func(rel, s string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	head := string(src)[:strings.Index(string(src), "variable \"queues\"")]
	write("modules/queues/main.tf", module)
	write("envs/prod/main.tf", head+"module \"q\" {\n  source = \"../../modules/queues\"\n}\n")
	write("envs/prod/terraform.tfstate", string(moved))
	home := os.Getenv("TERRAFY_HOME")
	if home == "" {
		home = t.TempDir()
	}
	cfg := config.Defaults()
	cfg.Gate.Lint = false
	cfg.Gate.Security = false
	cfg.Gate.MockPlan = "off"
	cfg.Terraform.PluginCacheDir = filepath.Join(home, "cache", "plugins")
	bin, err := terraform.Detect(context.Background(), "")
	if err != nil || bin == nil {
		t.Skip("terraform not found")
	}
	e := NewEngine(root, home, cfg, bin)
	cp := tools.NewCheckpoints()
	cp.BeginTurn()
	cp.SnapshotTree(root)
	g := &Gate{E: e, Env: &tools.Env{Root: root, WorkDir: root, Files: tools.NewFileTracker(), Checkpoints: cp}}

	// Renaming the queues in the shared module replaces prod's queues.
	write("modules/queues/main.tf", strings.Replace(module, `"atlas-${`, `"atlas-v2-${`, 1))
	text, ok := g.Check(context.Background(), []string{filepath.Join(root, "modules/queues/main.tf")}, nil)
	if ok || !strings.Contains(text, "Root module envs/prod, which uses a changed module") || !strings.Contains(text, "module.q.aws_sqs_queue.worker[0]") {
		t.Fatalf("the replacement in the root module that uses the change passed:\n%s", text)
	}
}

func TestWhyNoVirtualPlan(t *testing.T) {
	for err, want := range map[string]string{
		"init failed: Failed to query available provider packages: locked provider registry.terraform.io/hashicorp/aws 6.75.0 does not match configured version constraint ~> 5.0": "the change moves a provider to a version the code at the turn's start does not allow",
		"Error: Unsupported argument on main.tf line 3": "the module as the turn found it did not plan: Error: Unsupported argument on main.tf line 3",
	} {
		if got := whyNoVirtualPlan(err); got != want {
			t.Errorf("%q: %q, want %q", err, got, want)
		}
	}
}
