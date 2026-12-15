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

func TestCompareRound(t *testing.T) {
	g := &Gate{}
	isNew, resolved := g.compareRound("m", map[string]string{"a": "main.tf", "b": "main.tf"}, []string{"main.tf"})
	if len(isNew) != 0 || resolved != 0 {
		t.Fatalf("first round: new %v resolved %d", isNew, resolved)
	}
	// b fixed, c introduced in a checked file, d in a file not checked before.
	isNew, resolved = g.compareRound("m", map[string]string{"a": "main.tf", "c": "main.tf", "d": "iam.tf"}, []string{"main.tf", "iam.tf"})
	if !isNew["c"] || isNew["a"] || isNew["d"] || resolved != 1 {
		t.Fatalf("second round: new %v resolved %d", isNew, resolved)
	}
	// Other modules are independent.
	isNew, _ = g.compareRound("other", map[string]string{"x": "main.tf"}, nil)
	if len(isNew) != 0 {
		t.Fatalf("other module: new %v", isNew)
	}
}

func TestGateReportsDuplicateResources(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.tf", "resource \"aws_s3_bucket\" \"logs\" {}\n")
	write("b.tf", "resource \"aws_s3_bucket\" \"logs\" {}\ndata \"aws_caller_identity\" \"me\" {}\n")
	cfg := config.Defaults()
	cfg.Gate.Validate = false
	cfg.Gate.Security = false
	cfg.Gate.Lint = false
	e := NewEngine(dir, t.TempDir(), cfg, nil)
	env := &tools.Env{Root: dir, WorkDir: dir, Files: tools.NewFileTracker(), Checkpoints: tools.NewCheckpoints()}
	g := &Gate{E: e, Env: env}
	text, ok := g.CheckModule(context.Background(), dir, nil, nil)
	if ok || !strings.Contains(text, "aws_s3_bucket.logs is declared twice") {
		t.Fatalf("ok=%v\n%s", ok, text)
	}
}

func TestMockTypeErrorsBlock(t *testing.T) {
	real := `network.tf line 84, in resource "aws_route_table" "private": Invalid for_each argument: 84: for_each = local.azs The given "for_each" argument value is unsuitable: the "for_each" argument must be a map, or set of strings, and you have provided a value of type list of string.`
	if !mockTypeErrorRE.MatchString(real) {
		t.Error("for_each over a list not recognized")
	}
	mock := `main.tf line 12, in resource "aws_subnet" "a": Invalid function argument: cidrsubnet: invalid CIDR address "mock-string"`
	if mockTypeErrorRE.MatchString(mock) {
		t.Error("a value error from mock data was taken for a type error")
	}
}
