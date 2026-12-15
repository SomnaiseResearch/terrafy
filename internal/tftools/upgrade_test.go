package tftools

import (
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// TestUpgradeProviderLookup: a local name resolves through the module's
// required_providers, and the module's constraint is found by address.
func TestUpgradeProviderLookup(t *testing.T) {
	m := &terraform.Module{RequiredProviders: map[string]terraform.ProviderReq{
		"aws":     {Source: "hashicorp/aws", Version: "~> 5.0"},
		"cluster": {Source: "hashicorp/kubernetes", Version: ">= 2.20"},
	}}
	for in, want := range map[string]string{"cluster": "hashicorp/kubernetes", "aws": "hashicorp/aws", "random": "hashicorp/random", "integrations/github": "integrations/github", "": ""} {
		if got := providerSource(m, in); got != want {
			t.Errorf("providerSource(%q) = %q, want %q", in, got, want)
		}
	}
	if got := moduleConstraint(m, "registry.terraform.io/hashicorp/kubernetes"); got != ">= 2.20" {
		t.Errorf("constraint %q", got)
	}
	if got := moduleConstraint(m, "registry.terraform.io/hashicorp/random"); got != "" {
		t.Errorf("constraint for a provider the module does not set: %q", got)
	}
}
