package tf

import (
	"github.com/SomnaiseResearch/terra/internal/project"
	"strings"
	"testing"
)

func TestImpact(t *testing.T) {
	p, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Root.Close()
	original := `resource "terraform_data" "old" {}`
	if err := p.Root.WriteFile("a.tf", []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ src, expected string }{
		{`resource "terraform_data" "new" {}`, "disappears"},
		{`resource "terraform_data" "old" { count=1 }`, "single to count"},
		{`resource "terraform_data" "new" {}
moved {
 from=terraform_data.old
 to=terraform_data.new
}`, "moved to"},
		{`resource "terraform_data" "new" {}
moved {
 from=terraform_data.old[1]
 to=terraform_data.new[1]
}`, "disappears"},
	} {
		clear(p.Pending)
		change, err := p.Propose("a.tf", original, test.src)
		if err != nil {
			t.Fatal(err)
		}
		p.Pending["a.tf"] = change
		got, err := Impact(p)
		if err != nil || !strings.Contains(got, test.expected) {
			t.Fatal(test, got, err)
		}
	}
}
