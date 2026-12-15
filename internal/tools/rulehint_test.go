package tools

import (
	"encoding/json"
	"testing"
)

func TestRuleHintIsNarrow(t *testing.T) {
	root := t.TempDir()
	env := &Env{Root: root, WorkDir: root}
	cases := map[string]string{
		"terraform -chdir=infra init":            "bash(terraform -chdir=infra init*)",
		"cd infra && terraform plan -out=tfplan": "bash(terraform plan -out=tfplan*)",
		"git push origin main":                   "bash(git push origin*)",
		"rm notes.txt":                           "bash(rm notes.txt*)",
		"grep -r token /etc":                     "bash(grep -r token /etc)",
	}
	for line, want := range cases {
		in, _ := json.Marshal(map[string]string{"command": line})
		a, err := BashTool{}.Describe(env, in)
		if err != nil {
			t.Fatal(err)
		}
		if a.RuleHint != want {
			t.Errorf("%q: hint %q, want %q", line, a.RuleHint, want)
		}
	}
}
