package terraform

import (
	"strings"
	"testing"
)

func TestExecConstructs(t *testing.T) {
	got := ExecConstructs("testdata/exec")
	want := map[string]string{
		"data.external.token":                      "plan",
		"data.external.probe":                      "plan",
		"data.external.json_hidden":                "plan",
		"terraform_data.bootstrap":                 "apply",
		"(module at modules/web) aws_instance.web": "apply",
	}
	found := map[string]string{}
	for _, c := range got {
		found[c.Address] = c.Phase
		t.Log(c.String())
	}
	for addr, phase := range want {
		if found[addr] != phase {
			t.Errorf("%s: phase %q, want %q", addr, found[addr], phase)
		}
	}
	if len(got) != len(want) {
		t.Errorf("got %d constructs, want %d", len(got), len(want))
	}
	for _, c := range got {
		if c.Address == "terraform_data.bootstrap" && !strings.Contains(c.Detail, "echo hello") {
			t.Errorf("local-exec detail = %q", c.Detail)
		}
	}
}
