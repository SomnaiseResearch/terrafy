package tools

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestMemoryTool(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	env := &Env{Root: root, WorkDir: root}
	tool := MemoryTool{Home: home}
	run := func(in map[string]string) *Result {
		data, _ := json.Marshal(in)
		return tool.Run(context.Background(), env, data)
	}
	if r := run(map[string]string{"op": "remember", "text": "Every resource gets a CostCenter tag."}); r.IsError {
		t.Fatal(r.Content)
	}
	if r := run(map[string]string{"op": "remember", "text": "every resource gets a costcenter tag."}); r.Content != "Already remembered." {
		t.Fatalf("duplicate: %s", r.Content)
	}
	if r := run(map[string]string{"op": "remember", "text": "Answer in German.", "scope": "user"}); r.IsError {
		t.Fatal(r.Content)
	}
	if r := run(map[string]string{"op": "remember", "text": "The deploy key is AKIAIOSFODNN7EXAMPLE with secret wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"}); !r.IsError {
		t.Fatalf("a secret was stored: %s", r.Content)
	}
	list := run(map[string]string{"op": "list"}).Content
	if !strings.Contains(list, "- Every resource gets a CostCenter tag. (") || !strings.Contains(list, "- Answer in German. (") {
		t.Fatalf("list:\n%s", list)
	}
	data, _ := os.ReadFile(ProjectMemoryPath(root))
	if strings.Contains(string(data), "AKIA") || len(ReadMemory(ProjectMemoryPath(root))) != 1 {
		t.Fatalf("project memory:\n%s", data)
	}
	if r := run(map[string]string{"op": "forget", "text": "costcenter"}); !strings.HasPrefix(r.Content, "Forgot 1 entry") {
		t.Fatalf("forget: %s", r.Content)
	}
	if n := len(ReadMemory(ProjectMemoryPath(root))); n != 0 {
		t.Fatalf("%d entries left", n)
	}
}
