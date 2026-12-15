package terraform

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestBuiltinTypesMapToTheBuiltinProvider: terraform_data and
// terraform_remote_state come with Terraform. hashicorp/terraform is an
// unrelated old provider without terraform_data.
func TestBuiltinTypesMapToTheBuiltinProvider(t *testing.T) {
	const builtin = "terraform.io/builtin/terraform"
	m := &Module{RequiredProviders: map[string]ProviderReq{}}
	for typ, want := range map[string]string{"terraform_data": builtin, "terraform_remote_state": builtin, "aws_s3_bucket": "hashicorp/aws"} {
		if _, got := m.ProviderFor(typ, ""); got != want {
			t.Errorf("%s: provider %s, want %s", typ, got, want)
		}
	}
	// required_providers decides, as in Terraform: a source wins, and the
	// local name terraform without one is the built-in provider.
	for decl, want := range map[string]string{"{ source = \"hashicorp/terraform\" }": "hashicorp/terraform", "{}": builtin} {
		dir := t.TempDir()
		src := "terraform {\n  required_providers {\n    terraform = " + decl + "\n  }\n}\n"
		if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		mm, err := ScanModule(dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, got := mm.ProviderFor("terraform_remote_state", ""); got != want {
			t.Errorf("terraform = %s: provider %s, want %s", decl, got, want)
		}
	}
}

// TestBuiltinProviderSchemaLoads: the schema of the built-in provider
// comes from the binary; the lock file never lists it and nothing is
// downloaded.
func TestBuiltinProviderSchemaLoads(t *testing.T) {
	ctx := context.Background()
	bin, err := Detect(ctx, "")
	if err != nil {
		t.Skip("terraform not installed")
	}
	s := NewSchemaStore(&Runner{Bin: bin}, t.TempDir())
	l, err := s.LoadProvider(ctx, "terraform.io/builtin/terraform", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := l.Schema.ResourceSchemas["terraform_data"]; !ok {
		t.Errorf("no terraform_data in %s %s", l.Address, l.Version)
	}
	if _, ok := l.Schema.DataSourceSchemas["terraform_remote_state"]; !ok {
		t.Errorf("no terraform_remote_state in %s %s", l.Address, l.Version)
	}
	// A module with terraform_data finds it among its schemas, so the
	// schema check sees it instead of calling it unknown.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte("resource \"terraform_data\" \"x\" {\n  input = \"a\"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := ScanModule(dir)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := s.Load(ctx, m, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, found := Find(loaded, "resource", "terraform_data"); !found {
		t.Fatalf("terraform_data not found in the module's schemas %v", loaded)
	}
	src := []byte("resource \"terraform_data\" \"x\" {\n  input = \"a\"\n  inputs = \"b\"\n}\n")
	issues := CheckFile(filepath.Join(dir, "main.tf"), src, m, loaded)
	if len(issues) != 1 || issues[0].Line != 3 {
		t.Fatalf("want one issue for the unknown argument on line 3, got %v", issues)
	}
}
