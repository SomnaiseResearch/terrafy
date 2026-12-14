package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terra/internal/project"
	"github.com/SomnaiseResearch/terra/internal/tools"
)

func TestRepairWithRealTerraform(t *testing.T) {
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("requires terraform")
	}
	root := t.TempDir()
	p, err := project.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Root.Close()
	kit := &tools.Kit{Project: p, Approve: func(action, detail string) bool { return action == "Verify proposed Terraform" }}
	step := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Messages []message
			Tools    []json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
			return
		}
		if r.URL.Path != "/v1/chat/completions" || len(input.Tools) < 10 || len(input.Messages) == 0 {
			t.Error("wrong request")
			return
		}
		last := input.Messages[len(input.Messages)-1].Content
		m := message{Role: "assistant", Content: "Review the validated diff."}
		use := func(name string, args map[string]string) {
			arg, _ := json.Marshal(args)
			c := call{ID: "c", Type: "function"}
			c.Function.Name = name
			c.Function.Arguments = string(arg)
			m.Calls = []call{c}
			m.Content = ""
		}
		switch step {
		case 0:
			use("stage", map[string]string{"path": "main.tf", "old": "", "new": `resource "terraform_data" "sample" { imaginary = "hello" }`})
		case 1: // Deliberately finish too early to exercise the verification checkpoint.
		case 2:
			if !strings.Contains(last, "Unsupported argument") {
				t.Errorf("missing feedback %s", last)
			}
			use("stage", map[string]string{"path": "main.tf", "old": "imaginary", "new": "input"})
		case 3:
			use("verify", map[string]string{})
		case 4:
			if !strings.Contains(last, "validation passed") {
				t.Error(last)
			}
		default:
			t.Error("extra model call")
		}
		step++
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": m}}, "usage": map[string]int{"total_tokens": 12}})
	}))
	defer server.Close()
	s := Session{Config: Config{BaseURL: server.URL + "/v1", Model: "fixture"}, Kit: kit}
	_, err = s.Run(t.Context(), "Create a terraform_data resource")
	if err != nil {
		t.Fatal(err)
	}
	if s.Tokens != 60 || !strings.Contains(p.Diff(), "input") || kit.Verdict != "Root validated" {
		t.Fatal(s.Status(), p.Diff())
	}
	if _, err := os.Stat(root + "/main.tf"); !os.IsNotExist(err) {
		t.Fatal("model persisted a change")
	}
}

func TestEndpointIsolation(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-only")
	t.Setenv("TERRA_API_KEY", "")
	t.Setenv("TERRA_BASE_URL", "http://example.org")
	t.Setenv("TERRA_MODEL", "local")
	c := FromEnv()
	if c.Key != "" || c.Ready() == nil {
		t.Fatal("unsafe credential or transport handling")
	}
}

func TestEditRejectsFalseSuccess(t *testing.T) {
	p, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Root.Close()
	step := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input map[string]any
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
		}
		if step == 1 && input["tool_choice"] != "required" {
			t.Error("missing tool requirement after an empty edit")
		}
		step++
		w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"Files updated successfully."}}]}`))
	}))
	defer server.Close()
	s := Session{Config: Config{BaseURL: server.URL, Model: "test"}, Kit: &tools.Kit{Project: p}}
	if _, err := s.Edit(t.Context(), "Make a change"); err == nil || step != 2 {
		t.Fatal("accepted a fabricated success")
	}
}
