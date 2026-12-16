package cli

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// TestReviewRootsAndReaders: the review plans the changed root module
// virtually and blocks when the branch removes an output another root
// module reads through terraform_remote_state.
func TestReviewRootsAndReaders(t *testing.T) {
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("terraform not installed")
	}
	if bin, err := terraform.Detect(context.Background(), "terraform"); err != nil || !atLeast111(bin.Version) {
		t.Skip("needs terraform 1.11 or later")
	}
	r := newReviewRepo(t)
	r.write("network/main.tf", "resource \"terraform_data\" \"vpc\" {\n  input = \"10.0.0.0/16\"\n}\n\noutput \"vpc_id\" {\n  value = terraform_data.vpc.id\n}\n\noutput \"name\" {\n  value = \"net\"\n}\n")
	r.write("app/main.tf", "data \"terraform_remote_state\" \"net\" {\n  backend = \"local\"\n  config = {\n    path = \"../network/terraform.tfstate\"\n  }\n}\n\n"+
		"resource \"terraform_data\" \"app\" {\n  input = data.terraform_remote_state.net.outputs.vpc_id\n}\n")
	r.commit("base")
	r.git("checkout", "-q", "-b", "change")
	r.write("network/main.tf", "resource \"terraform_data\" \"vpc\" {\n  input = \"10.1.0.0/16\"\n}\n\noutput \"name\" {\n  value = \"net\"\n}\n")
	r.commit("change")
	out, err := review(t, r.dir, "--base", "main")
	var ee exitError
	if !errors.As(err, &ee) || ee.code != 2 {
		t.Fatalf("a removed output another root reads blocks: %v\n%s", err, out)
	}
	for _, want := range []string{
		"### 🔎 What the branch does to `network`",
		"**Plan:** 0 to add, 1 to change, 0 to destroy.",
		"✏️ update `terraform_data.vpc`: `input`: `\"10.0.0.0/16\"` → `\"10.1.0.0/16\"`",
		"Outputs: 🗑️ `vpc_id`",
		"- `app` through `data.terraform_remote_state.net`: `vpc_id`",
		"❌ `app` reads output `vpc_id` through `data.terraform_remote_state.net`; the branch removes it",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	// --virtual-plans 0 leaves the plans out; the readers check stays.
	out, _ = review(t, r.dir, "--base", "main", "--virtual-plans", "0")
	if strings.Contains(out, "**Plan:**") || !strings.Contains(out, "the branch removes it") {
		t.Errorf("without virtual plans:\n%s", out)
	}
}
