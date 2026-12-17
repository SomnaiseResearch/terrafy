package eval

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/SomnaiseResearch/terrafy/internal/proc"
)

// External is another coding agent that the evaluation runs as a variant
// (evals/agents.yaml), so the same tasks, start states and checks compare
// Terrafy with it. It runs as a command in the task's workspace.
type External struct {
	// Command is the command line. {prompt} is the task's prompt, {model}
	// the evaluation model as provider/model, {provider} and {model_id} its
	// two parts. A relative path with a slash as the program is relative to
	// the directory of the agents file.
	Command []string `yaml:"command"`
	// Env adds environment variables. Values take the same placeholders,
	// and ${VAR} reads the evaluator's environment, so keys stay out of the
	// file.
	Env map[string]string `yaml:"env"`
	// Output is the format of the agent's standard output, from which tool
	// calls, model requests and tokens are read: claude-stream-json,
	// opencode-json, or empty when the output reports none of them.
	Output string `yaml:"output"`
	// Version is a command that prints the agent's version for the results.
	Version []string `yaml:"version"`
}

// Output formats of external agents.
const (
	OutputClaudeStream = "claude-stream-json"
	OutputOpenCode     = "opencode-json"
)

// LoadAgents reads the external agents of an agents file.
func LoadAgents(path string) (map[string]External, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f struct {
		Agents map[string]External `yaml:"agents"`
	}
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	dir, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	for name, x := range f.Agents {
		switch {
		case name == "full" || name == "bare":
			return nil, fmt.Errorf("%s: %q is a Terrafy variant, not an external agent", path, name)
		case len(x.Command) == 0:
			return nil, fmt.Errorf("%s: agent %s has no command", path, name)
		case !strings.Contains(strings.Join(x.Command, " "), "{prompt}"):
			return nil, fmt.Errorf("%s: the command of agent %s does not pass {prompt}", path, name)
		case x.Output != "" && x.Output != OutputClaudeStream && x.Output != OutputOpenCode:
			return nil, fmt.Errorf("%s: agent %s: unknown output %q (want %s, %s or none)", path, name, x.Output, OutputClaudeStream, OutputOpenCode)
		}
		x.Command = append([]string(nil), x.Command...)
		x.Command[0] = resolveProgram(dir, x.Command[0])
		if len(x.Version) > 0 {
			x.Version = append([]string(nil), x.Version...)
			x.Version[0] = resolveProgram(dir, x.Version[0])
		}
		f.Agents[name] = x
	}
	return f.Agents, nil
}

// resolveProgram makes a relative program path with a slash absolute
// against dir; a bare name is left for the PATH.
func resolveProgram(dir, prog string) string {
	if filepath.IsAbs(prog) || !strings.ContainsAny(prog, `/\`) {
		return prog
	}
	return filepath.Join(dir, prog)
}

// expand fills the placeholders of one value: ${VAR} first, from the
// environment, then {prompt} and the model, so that a dollar sign in a
// prompt stays as it is.
func expand(s, prompt, model string) string {
	provider, id, ok := strings.Cut(model, "/")
	if !ok {
		provider, id = "", model
	}
	s = os.Expand(s, os.Getenv)
	return strings.NewReplacer("{prompt}", prompt, "{model}", model, "{provider}", provider, "{model_id}", id).Replace(s)
}

// AgentVersion runs the agent's version command; empty when it has none or
// it fails.
func AgentVersion(ctx context.Context, x External) string {
	if len(x.Version) == 0 {
		return ""
	}
	vctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(vctx, x.Version[0], x.Version[1:]...)
	proc.Group(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return strings.TrimSpace(line)
}

// runExternal runs an external agent on one task in ws and fills res: the
// time, and tool calls, requests and tokens where its output reports them.
// The agent's output goes to ws + ".log", next to the workspace, so the
// checks never see it.
func runExternal(ctx context.Context, x External, ws, prompt, model string, extraEnv []string, timeout time.Duration, res *Result) {
	argv := make([]string, len(x.Command))
	for i, a := range x.Command {
		argv[i] = expand(a, prompt, model)
	}
	env := append(os.Environ(), extraEnv...)
	keys := make([]string, 0, len(x.Env))
	for k := range x.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		env = append(env, k+"="+expand(x.Env[k], prompt, model))
	}
	logf, err := os.Create(ws + ".log")
	if err != nil {
		res.AgentError = err.Error()
		return
	}
	defer logf.Close()

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	cmd.Dir = ws
	cmd.Env = env
	var stdout bytes.Buffer
	cmd.Stdout = io.MultiWriter(&stdout, logf)
	cmd.Stderr = logf
	proc.Group(cmd)
	start := time.Now()
	err = cmd.Run()
	res.Seconds = time.Since(start).Seconds()
	switch {
	case errors.Is(runCtx.Err(), context.DeadlineExceeded):
		res.AgentError = fmt.Sprintf("stopped after the time limit of %s", timeout)
	case err != nil:
		res.AgentError = fmt.Sprintf("%s: %v", filepath.Base(argv[0]), err)
	}

	switch x.Output {
	case OutputClaudeStream:
		res.NoUsage = !parseClaudeStream(stdout.Bytes(), res)
	case OutputOpenCode:
		res.NoUsage = !parseOpenCode(stdout.Bytes(), res)
	default:
		res.NoUsage = true
	}
}

// eachJSONLine calls fn with every line of data that is a JSON object.
func eachJSONLine(data []byte, fn func(line []byte)) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		if line := bytes.TrimSpace(sc.Bytes()); len(line) > 0 && line[0] == '{' {
			fn(line)
		}
	}
}

// parseClaudeStream reads Claude Code's stream-json output: the tool_use
// blocks of assistant messages, and the turns and usage of the final result
// event. It reports whether the result event was there.
func parseClaudeStream(data []byte, res *Result) bool {
	found := false
	eachJSONLine(data, func(line []byte) {
		var ev struct {
			Type    string `json:"type"`
			Message struct {
				Content []struct {
					Type string `json:"type"`
					Name string `json:"name"`
				} `json:"content"`
			} `json:"message"`
			NumTurns int `json:"num_turns"`
			Usage    struct {
				Input      int `json:"input_tokens"`
				CacheWrite int `json:"cache_creation_input_tokens"`
				CacheRead  int `json:"cache_read_input_tokens"`
				Output     int `json:"output_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal(line, &ev) != nil {
			return
		}
		switch ev.Type {
		case "assistant":
			for _, b := range ev.Message.Content {
				if b.Type == "tool_use" {
					res.ToolCalls++
					res.Tools[b.Name]++
				}
			}
		case "result":
			found = true
			res.Requests = ev.NumTurns
			res.Input = ev.Usage.Input + ev.Usage.CacheWrite
			res.Cached = ev.Usage.CacheRead
			res.Output = ev.Usage.Output
		}
	})
	return found
}

// parseOpenCode reads the events of `opencode run --format json`: one
// tool_use event per tool call and one step_finish event per model request,
// with its tokens. It reports whether any request was there.
func parseOpenCode(data []byte, res *Result) bool {
	found := false
	eachJSONLine(data, func(line []byte) {
		var ev struct {
			Type string `json:"type"`
			Part struct {
				Tool   string `json:"tool"`
				Tokens struct {
					Input     int `json:"input"`
					Output    int `json:"output"`
					Reasoning int `json:"reasoning"`
					Cache     struct {
						Read  int `json:"read"`
						Write int `json:"write"`
					} `json:"cache"`
				} `json:"tokens"`
			} `json:"part"`
		}
		if json.Unmarshal(line, &ev) != nil {
			return
		}
		switch ev.Type {
		case "tool_use":
			res.ToolCalls++
			res.Tools[ev.Part.Tool]++
		case "step_finish":
			found = true
			res.Requests++
			t := ev.Part.Tokens
			res.Input += t.Input + t.Cache.Write
			res.Cached += t.Cache.Read
			res.Output += t.Output + t.Reasoning
		}
	})
	return found
}
