package tf

import (
	"github.com/SomnaiseResearch/terra/internal/project"
	"strings"
	"testing"
)

func TestRename(t *testing.T) {
	p, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Root.Close()
	if err = p.Root.WriteFile("main.tf", []byte(`resource "terraform_data" "old" {
 input = "terraform_data.old"
}
# terraform_data.old
moved {
 from = terraform_data.first
 to = terraform_data.old
}
`), 0600); err != nil {
		t.Fatal(err)
	}
	if err = p.Root.WriteFile("outputs.tf", []byte(`output "hello" { value = terraform_data.old[0].output }`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := RenameResource(p, "terraform_data.old", "new"); err != nil {
		t.Fatal(err)
	}
	a, _ := p.Read("main.tf")
	b, _ := p.Read("outputs.tf")
	for _, part := range []string{`"terraform_data" "new"`, `"terraform_data.old"`, "# terraform_data.old", "terraform_data.first", "from = terraform_data.old", "terraform_data.new", "terraform_data.new[0].output"} {
		if !strings.Contains(string(a)+string(b), part) {
			t.Errorf("missing %s in %s %s", part, a, b)
		}
	}
}
