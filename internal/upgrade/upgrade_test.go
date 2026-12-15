package upgrade

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/zclconf/go-cty/cty"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

const awsAddr = "registry.terraform.io/hashicorp/aws"

func schema(version string, attrs map[string]*tfjson.SchemaAttribute) terraform.Loaded {
	return terraform.Loaded{Address: awsAddr, Version: version, Schema: &tfjson.ProviderSchema{
		ResourceSchemas: map[string]*tfjson.Schema{"aws_thing": {Block: &tfjson.SchemaBlock{Attributes: attrs}}},
	}}
}

func opt() *tfjson.SchemaAttribute {
	return &tfjson.SchemaAttribute{AttributeType: cty.String, Optional: true}
}

// TestCompareKeepsWhatOnlyTheTargetReports: an argument the target
// removed and one it now requires break, one it deprecates is listed as
// deprecated, and a problem both versions have is not the upgrade's.
func TestCompareKeepsWhatOnlyTheTargetReports(t *testing.T) {
	dir := t.TempDir()
	src := "resource \"aws_thing\" \"x\" {\n  name   = \"a\"\n  old    = \"b\"\n  legacy = \"c\"\n  typo   = \"d\"\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	m := &terraform.Module{Dir: dir, Rel: ".", Files: []string{"main.tf"},
		RequiredProviders: map[string]terraform.ProviderReq{"aws": {Source: "hashicorp/aws"}}}
	current := map[string]terraform.Loaded{awsAddr: schema("5.100.0", map[string]*tfjson.SchemaAttribute{"name": opt(), "old": opt(), "legacy": opt()})}
	deprecated := opt()
	deprecated.Deprecated = true
	target := schema("6.2.0", map[string]*tfjson.SchemaAttribute{"name": opt(), "legacy": deprecated,
		"region_id": {AttributeType: cty.String, Required: true}})
	r, err := Compare(m, os.ReadFile, current, target)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range r.Changes {
		got = append(got, c.Message)
	}
	all := strings.Join(got, "\n")
	if r.From != "5.100.0" || r.To != "6.2.0" || r.Breaking() != 2 || len(r.Changes) != 3 {
		t.Fatalf("from %s to %s, %d breaking of %d:\n%s", r.From, r.To, r.Breaking(), len(r.Changes), all)
	}
	for _, want := range []string{`"old"`, `"region_id"`, `"legacy" is deprecated`} {
		if !strings.Contains(all, want) {
			t.Errorf("no change about %s:\n%s", want, all)
		}
	}
	if strings.Contains(all, "typo") {
		t.Errorf("a problem of both versions was listed:\n%s", all)
	}
	if !r.Changes[0].Breaks || r.Changes[2].Breaks {
		t.Errorf("breaking changes do not come first: %+v", r.Changes)
	}
	text := r.Text()
	if !strings.Contains(text, "hashicorp/aws from 5.100.0 to 6.2.0") || !strings.Contains(text, "main.tf:3 aws_thing.x") || !strings.Contains(text, "major version") {
		t.Errorf("text:\n%s", text)
	}
}

func TestConstraint(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "latest": "", "6": ">= 6.0.0, < 7.0.0", "6.2": "~> 6.2.0", "6.2.1": "= 6.2.1", "~> 5.0": "~> 5.0",
	} {
		if got, err := Constraint(in); err != nil || got != want {
			t.Errorf("Constraint(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := Constraint("six"); err == nil {
		t.Error("six was taken as a version")
	}
}

func TestGuideSlug(t *testing.T) {
	slugs := []string{"custom-service-endpoints", "version-5-upgrade", "version-6-upgrade", "resource-tagging"}
	if got := GuideSlug(slugs, 6); got != "version-6-upgrade" {
		t.Fatalf("got %q", got)
	}
	if got := GuideSlug([]string{"4.0-upgrade-guide", "3.0-upgrade-guide"}, 4); got != "4.0-upgrade-guide" {
		t.Fatalf("got %q", got)
	}
	if got := GuideSlug([]string{"version_5_upgrade", "version_6_upgrade", "provider_versions"}, 6); got != "version_6_upgrade" {
		t.Fatalf("google style: got %q", got)
	}
	if got := GuideSlug(slugs, 7); got != "" {
		t.Fatalf("a guide for 7: %q", got)
	}
}
