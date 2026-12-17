package eval

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestHelperAgent is not a test: runExternal starts the test binary with
// TERRAFY_EVAL_HELPER set, and it plays an external agent.
func TestHelperAgent(t *testing.T) {
	mode := os.Getenv("TERRAFY_EVAL_HELPER")
	if mode == "" {
		t.Skip("helper process for the external agent tests")
	}
	prompt := os.Args[len(os.Args)-1]
	switch mode {
	case "write":
		_ = os.WriteFile("main.tf", []byte("# "+prompt+"\n"), 0o644)
		fmt.Println(`{"type":"tool_use","part":{"tool":"write"}}`)
		fmt.Println(`{"type":"step_finish","part":{"tokens":{"input":100,"output":20,"reasoning":5,"cache":{"read":900,"write":0}}}}`)
		fmt.Println(`{"type":"tool_use","part":{"tool":"bash"}}`)
		fmt.Println(`{"type":"step_finish","part":{"tokens":{"input":10,"output":2,"reasoning":0,"cache":{"read":1000,"write":0}}}}`)
		fmt.Fprintln(os.Stderr, "key="+os.Getenv("EVAL_HELPER_KEY"))
	case "sleep":
		time.Sleep(30 * time.Second)
	case "fail":
		fmt.Fprintln(os.Stderr, "no model configured")
		os.Exit(3)
	}
	os.Exit(0)
}

func helperAgent(mode string, output string) External {
	return External{
		Command: []string{os.Args[0], "-test.run=TestHelperAgent", "--", "{prompt}"},
		Env:     map[string]string{"TERRAFY_EVAL_HELPER": mode, "EVAL_HELPER_KEY": "${EVAL_TEST_SECRET}"},
		Output:  output,
	}
}

func TestRunExternal(t *testing.T) {
	t.Setenv("EVAL_TEST_SECRET", "s3cr3t")
	ws := filepath.Join(t.TempDir(), "task-opencode-1")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	res := Result{Tools: map[string]int{}}
	runExternal(context.Background(), helperAgent("write", OutputOpenCode), ws, "a bucket for $LOGS", "deepseek/deepseek-flash", nil, time.Minute, &res)
	if res.AgentError != "" {
		t.Fatalf("agent error: %s", res.AgentError)
	}
	data, err := os.ReadFile(filepath.Join(ws, "main.tf"))
	if err != nil || string(data) != "# a bucket for $LOGS\n" {
		t.Fatalf("main.tf = %q, %v: the agent must run in the workspace with the prompt unchanged", data, err)
	}
	if res.ToolCalls != 2 || res.Tools["write"] != 1 || res.Tools["bash"] != 1 || res.Requests != 2 {
		t.Errorf("tool calls %d %v, requests %d", res.ToolCalls, res.Tools, res.Requests)
	}
	if res.Input != 110 || res.Cached != 1900 || res.Output != 27 || res.NoUsage {
		t.Errorf("tokens in %d cached %d out %d, no usage %v", res.Input, res.Cached, res.Output, res.NoUsage)
	}
	if res.Seconds <= 0 {
		t.Errorf("seconds = %v", res.Seconds)
	}
	log, err := os.ReadFile(ws + ".log")
	if err != nil || !strings.Contains(string(log), "key=s3cr3t") || !strings.Contains(string(log), `"tool":"write"`) {
		t.Errorf("log next to the workspace = %q, %v (want both streams and ${VAR} from the environment)", log, err)
	}
	if _, err := os.Stat(filepath.Join(ws, ".log")); err == nil {
		t.Error("the log must not land in the workspace, where the checks would see it")
	}
}

func TestRunExternalFailures(t *testing.T) {
	ws := t.TempDir()
	res := Result{Tools: map[string]int{}}
	start := time.Now()
	runExternal(context.Background(), helperAgent("sleep", ""), ws, "p", "m", nil, 300*time.Millisecond, &res)
	if !strings.Contains(res.AgentError, "time limit") || time.Since(start) > 20*time.Second {
		t.Errorf("after %s: agent error %q, want a stop at the time limit", time.Since(start), res.AgentError)
	}
	if !res.NoUsage {
		t.Error("an agent without a known output reports no usage")
	}

	res = Result{Tools: map[string]int{}}
	runExternal(context.Background(), helperAgent("fail", OutputClaudeStream), ws, "p", "m", nil, time.Minute, &res)
	if !strings.Contains(res.AgentError, "exit status 3") || !res.NoUsage {
		t.Errorf("agent error %q, no usage %v: a failed agent with no result event", res.AgentError, res.NoUsage)
	}
}

func TestLoadAgents(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) string {
		p := filepath.Join(dir, "agents.yaml")
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	agents, err := LoadAgents(write(`agents:
  local:
    command: [agents/run.sh, x, "{prompt}"]
    version: [agents/run.sh, --version]
    output: opencode-json
  onpath:
    command: [hermes, chat, -q, "{prompt}"]
`))
	if err != nil {
		t.Fatal(err)
	}
	if got := agents["local"].Command[0]; got != filepath.Join(dir, "agents", "run.sh") {
		t.Errorf("relative program = %s, want it next to the agents file", got)
	}
	if got := agents["local"].Version[0]; got != filepath.Join(dir, "agents", "run.sh") {
		t.Errorf("relative version program = %s", got)
	}
	if got := agents["onpath"].Command[0]; got != "hermes" {
		t.Errorf("program on the PATH = %s, want it unchanged", got)
	}
	for body, want := range map[string]string{
		"agents:\n  full:\n    command: [x, \"{prompt}\"]\n":                              "Terrafy variant",
		"agents:\n  x:\n    command: [x, run]\n":                                          "does not pass {prompt}",
		"agents:\n  x:\n    command: []\n":                                                "no command",
		"agents:\n  x:\n    command: [x, \"{prompt}\"]\n    output: xml\n":                "unknown output",
		"agents:\n  x:\n    command: [x, \"{prompt}\"]\n    output: claude-stream-json\n": "",
	} {
		_, err := LoadAgents(write(body))
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%q: error %v, want %q", body, err, want)
		}
	}
}

func TestExpand(t *testing.T) {
	t.Setenv("EVAL_TEST_KEY", "k1")
	got := expand("${EVAL_TEST_KEY}|{model}|{provider}|{model_id}|{prompt}", "costs $HOME and ${X}", "deepseek/deepseek-flash")
	if want := "k1|deepseek/deepseek-flash|deepseek|deepseek-flash|costs $HOME and ${X}"; got != want {
		t.Errorf("expand = %q, want %q", got, want)
	}
	if got := expand("{provider}:{model_id}", "", "local-model"); got != ":local-model" {
		t.Errorf("a model without provider: %q", got)
	}
}

func TestParseClaudeStream(t *testing.T) {
	out := `{"type":"system","subtype":"init"}
{"type":"assistant","message":{"content":[{"type":"thinking"},{"type":"tool_use","name":"Write"}]}}
not json
{"type":"assistant","message":{"content":[{"type":"text"},{"type":"tool_use","name":"Bash"},{"type":"tool_use","name":"Bash"}]}}
{"type":"result","subtype":"success","num_turns":4,"usage":{"input_tokens":1200,"cache_creation_input_tokens":300,"cache_read_input_tokens":37000,"output_tokens":1500}}
`
	res := Result{Tools: map[string]int{}}
	if !parseClaudeStream([]byte(out), &res) {
		t.Fatal("result event not found")
	}
	if res.ToolCalls != 3 || res.Tools["Bash"] != 2 || res.Tools["Write"] != 1 || res.Requests != 4 {
		t.Errorf("tool calls %d %v, requests %d", res.ToolCalls, res.Tools, res.Requests)
	}
	if res.Input != 1500 || res.Cached != 37000 || res.Output != 1500 {
		t.Errorf("tokens in %d cached %d out %d", res.Input, res.Cached, res.Output)
	}
	if parseClaudeStream([]byte(`{"type":"assistant","message":{"content":[]}}`), &Result{Tools: map[string]int{}}) {
		t.Error("output without a result event has no usage")
	}
}

func TestMarkdownExternalAgents(t *testing.T) {
	rs := []Result{
		{Task: "a", Variant: "full", ToolCalls: 10, Input: 1000, Cached: 9000, Output: 500, Seconds: 30, Checks: Checks{Pass: true}},
		{Task: "a", Variant: "hermes", Agent: "Hermes Agent v0.19.0", NoUsage: true, Seconds: 50},
		{Task: "a", Variant: "opencode", Agent: "1.19.6", ToolCalls: 4, Input: 200, Cached: 800, Output: 100, Seconds: 20, Checks: Checks{Pass: true}},
	}
	md := Markdown(rs, "deepseek/deepseek-flash", time.Now())
	for _, want := range []string{
		"| hermes | 1 |",
		"n/a | 50 s | n/a | n/a |",
		"| opencode | 1 |",
		"4.0 | 20 s | 1k (80%) | 0k |",
		"External agents: hermes (`Hermes Agent v0.19.0`), opencode (`1.19.6`).",
		"| a |  |  | hermes | **no** | **no** | **no** | n/a | 50 s |",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("report lacks %q:\n%s", want, md)
		}
	}
}
