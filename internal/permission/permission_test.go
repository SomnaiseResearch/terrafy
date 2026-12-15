package permission

import (
	"encoding/json"
	"testing"

	"github.com/SomnaiseResearch/terra/internal/tools"
)

func bashAction(t *testing.T, line string) tools.Action {
	t.Helper()
	in, _ := json.Marshal(map[string]string{"command": line})
	a, err := tools.BashTool{}.Describe(&tools.Env{Root: "/p", WorkDir: "/p"}, in)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestCheck(t *testing.T) {
	e, err := New(Config{
		Mode:           ModeDefault,
		Allow:          []string{"bash(terraform plan*)", "edit(modules/**)"},
		Deny:           []string{"bash(terraform state *)"},
		ProtectedPaths: []string{"**/*.tfstate"},
		Root:           "/p",
	})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		action tools.Action
		want   Decision
	}{
		{"read-only command runs", bashAction(t, "ls -la"), Allow},
		{"allowed plan", bashAction(t, "terraform plan -out=tfplan"), Allow},
		{"safe prefix plus allowed plan", bashAction(t, "cd envs/dev && terraform plan"), Allow},
		{"allowed plan chained with rm asks", bashAction(t, "terraform plan && rm main.tf"), Ask},
		{"apply forbidden", bashAction(t, "terraform apply -auto-approve"), Deny},
		{"deny rule", bashAction(t, "terraform state mv a b"), Deny},
		{"init asks", bashAction(t, "terraform init"), Ask},
		{"edit in allowed dir", tools.Action{Tool: "edit", Kind: tools.KindEdit, Risk: tools.RiskNormal, Paths: []string{"/p/modules/vpc/main.tf"}}, Allow},
		{"edit elsewhere asks", tools.Action{Tool: "edit", Kind: tools.KindEdit, Risk: tools.RiskNormal, Paths: []string{"/p/main.tf"}}, Ask},
		{"state file protected", tools.Action{Tool: "read", Kind: tools.KindRead, Risk: tools.RiskSafe, Paths: []string{"/p/terraform.tfstate"}}, Deny},
	}
	for _, c := range cases {
		if got := e.Check(c.action); got.Decision != c.want {
			t.Errorf("%s: got %s (%s), want %s", c.name, got.Decision, got.Reason, c.want)
		}
	}
}

func TestModes(t *testing.T) {
	edit := tools.Action{Tool: "edit", Kind: tools.KindEdit, Risk: tools.RiskNormal, Paths: []string{"/p/main.tf"}}
	e, _ := New(Config{Mode: ModeAcceptEdits, Root: "/p"})
	if got := e.Check(edit); got.Decision != Allow {
		t.Errorf("accept-edits: got %s", got.Decision)
	}
	e.SetMode(ModePlan)
	if got := e.Check(edit); got.Decision != Deny {
		t.Errorf("plan: got %s", got.Decision)
	}
	e.SetMode(ModeAuto)
	if got := e.Check(bashAction(t, "terraform init")); got.Decision != Allow {
		t.Errorf("auto normal: got %s", got.Decision)
	}
	if got := e.Check(bashAction(t, "rm -rf .terraform")); got.Decision != Ask {
		t.Errorf("auto dangerous should still ask: got %s", got.Decision)
	}
	if got := e.Check(bashAction(t, "terraform destroy")); got.Decision != Deny {
		t.Errorf("auto forbidden: got %s", got.Decision)
	}
}

func TestSessionRule(t *testing.T) {
	e, _ := New(Config{Root: "/p"})
	a := bashAction(t, "terraform init -upgrade")
	if e.Check(a).Decision != Ask {
		t.Fatal("expected ask before the session rule")
	}
	if err := e.AllowForSession(a.RuleHint); err != nil {
		t.Fatal(err)
	}
	if got := e.Check(a); got.Decision != Allow {
		t.Fatalf("after session rule %q: got %s", a.RuleHint, got.Decision)
	}
}

// Reaching outside the project asks in every mode, auto included; an allow
// rule lifts it.
func TestOutsideAsksInEveryMode(t *testing.T) {
	outside := tools.Action{Tool: "bash", Kind: tools.KindExecute, Risk: tools.RiskNormal, Target: "grep -r acme /tmp",
		Outside: []string{"/tmp"}}
	for _, m := range []Mode{ModeDefault, ModeAcceptEdits, ModeAuto} {
		e, _ := New(Config{Mode: m, Root: "/p"})
		if v := e.Check(outside); v.Decision != Ask {
			t.Errorf("%s: %v, want ask", m, v)
		}
	}
	e, _ := New(Config{Mode: ModeAuto, Root: "/p", Allow: []string{"bash(grep -r acme*)"}})
	if v := e.Check(outside); v.Decision != Allow {
		t.Errorf("allow rule: %v", v)
	}
	inside := outside
	inside.Outside = nil
	if v := e.Check(inside); v.Decision != Allow {
		t.Errorf("auto mode inside the project: %v", v)
	}
}
