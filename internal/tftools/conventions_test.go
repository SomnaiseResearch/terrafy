package tftools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

func TestGateNotesNewResourcesThatBreakConventions(t *testing.T) {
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
	main := "locals {\n  tags = { Owner = \"platform\", Project = \"shop\" }\n}\n"
	for _, n := range []string{"a", "b", "c"} {
		main += "\nresource \"aws_sqs_queue\" \"" + n + "\" {\n  name = \"${var.prefix}-" + n + "\"\n  tags = local.tags\n}\n"
	}
	write("main.tf", "variable \"prefix\" {\n  type = string\n}\n\n"+main)
	cfg := config.Defaults()
	cfg.Gate.Validate = false
	cfg.Gate.Lint = false
	cfg.Gate.Security = false
	cfg.Gate.MockPlan = "off"
	e := NewEngine(root, t.TempDir(), cfg, nil)
	cp := tools.NewCheckpoints()
	cp.BeginTurn()
	cp.SnapshotTree(root)
	g := &Gate{E: e, Env: &tools.Env{Root: root, WorkDir: root, Files: tools.NewFileTracker(), Checkpoints: cp}}
	write("queue.tf", "resource \"aws_sqs_queue\" \"d\" {\n  name = \"jobs\"\n}\n")
	text, ok := g.CheckModule(context.Background(), root, []string{filepath.Join(root, "queue.tf")}, nil)
	if !ok {
		t.Fatalf("a convention blocked:\n%s", text)
	}
	for _, want := range []string{
		"convention: aws_sqs_queue.d has no tag Owner, Project, which 3 of 3 tagged resources here carry",
		`convention: aws_sqs_queue.d is named "jobs"; 3 of 4 names here start with "${var.prefix}-"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "aws_sqs_queue.a ") {
		t.Errorf("an old resource is noted:\n%s", text)
	}
}

func TestDecisionRecords(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "docs", "adr")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"0001-state-in-s3.md":    "# 1. Keep state in S3 with lockfiles\n\nStatus: accepted\n",
		"0002-cmk-everywhere.md": "Status: accepted\n\n# 2. Customer managed keys for every data store\n",
		"0003-no-title.md":       "no heading here\n",
		"README.md":              "# Decisions\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := decisionRecords(root, 20)
	want := []string{
		"1. Keep state in S3 with lockfiles (docs/adr/0001-state-in-s3.md)",
		"2. Customer managed keys for every data store (docs/adr/0002-cmk-everywhere.md)",
		"0003-no-title (docs/adr/0003-no-title.md)",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", got)
	}
	if got := decisionRecords(root, 2); len(got) != 3 || got[0] != "... and earlier records" {
		t.Fatalf("limit: %q", got)
	}
}
