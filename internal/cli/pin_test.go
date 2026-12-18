package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// TestPinCheckExit: pin --check exits with 0 only when everything was
// checked and is pinned, with 1 when a module call could not be resolved
// and nothing else needs a change, and with 2 when something needs a
// change, also when the check is incomplete. Text and JSON say whether the
// check covers everything.
func TestPinCheckExit(t *testing.T) {
	change := terraform.PinChange{File: "main.tf", Line: 1, Module: "vpc", Attr: "version", From: "~> 5.0", To: "5.8.1", Why: "versions ~> 5.0"}
	skipped := `module "app" in . (project root): git ls-remote https://example.com/app.git: exit status 128`
	gap := terraform.LockGap{File: ".terraform.lock.hcl", Providers: []string{"hashicorp/aws"}}
	for _, c := range []struct {
		name     string
		plan     terraform.PinPlan
		code     int
		complete bool
		text     []string
	}{
		{"all pinned", terraform.PinPlan{Pinned: 2}, 0, true,
			[]string{"Everything is pinned: 2 module source(s)"}},
		{"only unresolved calls", terraform.PinPlan{Skipped: []string{skipped}, Pinned: 1}, 1, false,
			[]string{"cannot pin " + skipped, "1 module source(s) were pinned already.", "The check is incomplete: 1 module call(s) could not be resolved."}},
		{"a change", terraform.PinPlan{Changes: []terraform.PinChange{change}}, 2, true,
			[]string{"Not pinned (1):", `main.tf:1 module "vpc" followed versions ~> 5.0: version = "5.8.1"`}},
		{"a lock file for one platform", terraform.PinPlan{Locks: []terraform.LockGap{gap}}, 2, true,
			[]string{".terraform.lock.hcl: hashicorp/aws"}},
		{"a change and an unresolved call", terraform.PinPlan{Changes: []terraform.PinChange{change}, Skipped: []string{skipped, skipped}}, 2, false,
			[]string{"Not pinned (1):", "cannot pin " + skipped, "The check is incomplete: 2 module call(s) could not be resolved."}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := pinCheckExit(&c.plan); got != c.code {
				t.Errorf("exit %d, want %d", got, c.code)
			}
			text := pinReport(&c.plan, true)
			for _, want := range c.text {
				if !strings.Contains(text, want) {
					t.Errorf("missing %q in\n%s", want, text)
				}
			}
			if strings.Contains(text, "incomplete") == c.complete {
				t.Errorf("complete is %v, but the text says\n%s", c.complete, text)
			}
			var got struct {
				Complete *bool    `json:"complete"`
				Skipped  []string `json:"skipped"`
			}
			if err := json.Unmarshal([]byte(pinJSON(&c.plan)), &got); err != nil {
				t.Fatal(err)
			}
			if got.Complete == nil || *got.Complete != c.complete || len(got.Skipped) != len(c.plan.Skipped) {
				t.Errorf("JSON %s", pinJSON(&c.plan))
			}
		})
	}
	// Without --check the report says that pinning left calls out.
	plan := terraform.PinPlan{Skipped: []string{skipped}}
	if text := pinReport(&plan, false); !strings.Contains(text, "Pinning is incomplete: 1 module call(s) could not be resolved.") {
		t.Errorf("pin without --check:\n%s", text)
	}
}
