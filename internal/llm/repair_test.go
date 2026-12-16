package llm

import (
	"encoding/json"
	"testing"
)

func TestRepairJSON(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"raw newline in a string", "{\"path\": \"main.tf\", \"content\": \"resource \\\"x\\\" \"y\" {\n}\n\"}", ""},
		{"newline and tab", "{\"content\": \"a\n\tb\"}", `{"content": "a\n\tb"}`},
		{"trailing commas", `{"a": [1, 2,], "b": {"c": 1,},}`, `{"a": [1, 2], "b": {"c": 1}}`},
		{"python literals", `{"force": True, "x": None, "y": False, "name": "True story"}`, `{"force": true, "x": null, "y": false, "name": "True story"}`},
		{"fence", "```json\n{\"dir\": \".\"}\n```", `{"dir": "."}`},
		{"text around", `Calling now: {"dir": "."} done`, `{"dir": "."}`},
		{"double encoded", `"{\"dir\": \"envs/prod\"}"`, `{"dir": "envs/prod"}`},
	}
	for _, c := range cases {
		got, ok := RepairJSON(c.in)
		if c.want == "" {
			// Unescaped quotes inside a string cannot be repaired safely.
			if ok && !json.Valid([]byte(got)) {
				t.Errorf("%s: returned invalid JSON %q", c.name, got)
			}
			continue
		}
		if !ok || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, ok, c.want)
		}
	}
	if _, ok := RepairJSON(`{"content": "half a fi`); ok {
		t.Error("cut off JSON was completed")
	}
	if got, ok := RepairJSON(`{"ok": 1}`); ok || got != `{"ok": 1}` {
		t.Errorf("valid JSON changed: %q %v", got, ok)
	}
}

func TestTextToolCalls(t *testing.T) {
	known := func(n string) bool { return n == "read" || n == "tf_validate" }
	text := "Let me look.\n<tool_call>\n{\"name\": \"read\", \"arguments\": {\"path\": \"main.tf\",}}\n</tool_call>\n<tool_call>{\"name\": \"rm_rf\", \"arguments\": {}}</tool_call>\n<tool_call>{\"name\": \"tf_validate\", \"parameters\": {\"dir\": \".\"}}</tool_call>"
	calls, rest := TextToolCalls(text, known)
	if len(calls) != 2 || calls[0].Name != "read" || string(calls[0].Input) != `{"path": "main.tf"}` || calls[1].Name != "tf_validate" || string(calls[1].Input) != `{"dir": "."}` {
		t.Fatalf("calls %+v", calls)
	}
	if rest != "Let me look.\n\n<tool_call>{\"name\": \"rm_rf\", \"arguments\": {}}</tool_call>" {
		t.Fatalf("rest %q", rest)
	}
}
