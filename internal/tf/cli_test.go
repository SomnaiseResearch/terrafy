package tf

import (
	"github.com/SomnaiseResearch/terra/internal/project"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestLiveProvider(t *testing.T) {
	dir := os.Getenv("TERRA_TEST_RANDOM_ROOT")
	if dir == "" {
		t.Skip("requires a trusted initialized random 3.7.2 fixture")
	}
	p, err := project.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Root.Close()
	docs, err := Docs(t.Context(), p, "hashicorp/random", "resource", "random_pet", "")
	if err != nil || !strings.Contains(docs, "v3.7.2/docs/resources/pet.md") {
		t.Fatalf("docs: %v", err)
	}
	schema, err := Schema(t.Context(), p, "hashicorp/random", "resource", "random_pet")
	if err != nil || !strings.Contains(schema, `id "string" read-only computed`) {
		t.Fatalf("%v %s", err, schema)
	}
	if _, err := Validate(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	draft, err := Draft(t.Context(), p, "hashicorp/random", "resource", "random_integer", "port")
	if err != nil || !strings.Contains(draft, "max = var.port_max") || strings.Contains(draft, "result =") {
		t.Fatal(draft, err)
	}
	proposal, err := p.Propose("port.tf", "", draft)
	if err != nil {
		t.Fatal(err)
	}
	p.Pending["port.tf"] = proposal
	if _, err := Validate(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	c, err := p.Propose("main.tf", "length = 2", "imaginary_argument = 1")
	if err != nil {
		t.Fatal(err)
	}
	p.Pending["main.tf"] = c
	if _, err := Validate(t.Context(), p); err == nil || !strings.Contains(err.Error(), "Unsupported argument") {
		t.Fatalf("expected real provider diagnostic, got %v", err)
	}
}
func TestLocalVerify(t *testing.T) {
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("terraform not installed")
	}
	p, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Root.Close()
	c, err := p.Propose("main.tf", "", `resource "terraform_data" "demo" { input="test" }`)
	if err != nil {
		t.Fatal(err)
	}
	p.Pending["main.tf"] = c
	if _, err := Validate(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Root.Stat("main.tf"); err == nil {
		t.Fatal("validation wrote to worktree")
	}
}
func TestPrivateAndUnpinned(t *testing.T) {
	p, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Root.Close()
	for _, src := range []string{"corp.example/private/aws", "hashicorp/aws", "hashicorp/../aws"} {
		if _, err := Docs(t.Context(), p, src, "resource", "aws_instance", ""); err == nil {
			t.Fatal("unexpected docs", src)
		}
	}
}
