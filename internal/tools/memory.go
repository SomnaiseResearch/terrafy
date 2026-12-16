package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"github.com/SomnaiseResearch/terrafy/internal/secrets"
)

// Memory files: one per project (shared with the team when committed) and
// one per user (across projects). Each entry is a Markdown list item.
const (
	MemoryFile       = "memory.md"
	maxMemoryEntries = 200
	maxMemoryText    = 500
)

// ProjectMemoryPath is the memory file of a project.
func ProjectMemoryPath(root string) string {
	return filepath.Join(root, brand.ProjectDirName, MemoryFile)
}

// UserMemoryPath is the memory file of the user, across projects.
func UserMemoryPath(home string) string { return filepath.Join(home, MemoryFile) }

// ReadMemory returns the entries of a memory file, oldest first.
func ReadMemory(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		if e, ok := strings.CutPrefix(strings.TrimSpace(line), "- "); ok && strings.TrimSpace(e) != "" {
			out = append(out, strings.TrimSpace(e))
		}
	}
	return out
}

var memoryMu sync.Mutex

func writeMemory(path string, entries []string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# " + brand.Name + " memory\n\nWhat the agent learned from you in earlier sessions. Edit or delete entries freely.\n\n")
	for _, e := range entries {
		b.WriteString("- " + e + "\n")
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// MemoryTool keeps what the user taught the agent between sessions.
type MemoryTool struct {
	// Home is the user's Terrafy home, for the memory across projects.
	Home string
}

func (MemoryTool) Name() string { return "memory" }
func (MemoryTool) Description() string {
	return "Remember for future sessions what the user taught you: a convention, a preference or a correction that will matter " +
		"again (naming, tagging, module layout, versions to use, what not to touch, how they want answers). One sentence per " +
		"entry, in the user's terms. scope=project (default) keeps it in this repository's .terrafy/memory.md, which the team " +
		"shares when it is committed; scope=user keeps it for this user across projects. op=list shows what is remembered, " +
		"op=forget removes the entries that contain the text. Do not store what the code or project files already say, task " +
		"details, or secrets: entries with credentials are refused."
}
func (MemoryTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"op":{"type":"string","enum":["remember","list","forget"]},
"text":{"type":"string","description":"remember: the entry; forget: text the entries to remove contain"},
"scope":{"type":"string","enum":["project","user"]}},
"required":["op"],"additionalProperties":false}`)
}
func (MemoryTool) Kind() Kind { return KindEdit }

type memoryInput struct {
	Op    string `json:"op"`
	Text  string `json:"text"`
	Scope string `json:"scope"`
}

func (t MemoryTool) path(env *Env, scope string) string {
	if scope == "user" {
		return UserMemoryPath(t.Home)
	}
	return ProjectMemoryPath(env.Root)
}

func (t MemoryTool) Describe(env *Env, input json.RawMessage) (Action, error) {
	var in memoryInput
	if err := Decode(input, &in); err != nil {
		return Action{}, err
	}
	p := t.path(env, in.Scope)
	a := Action{Tool: "memory", Kind: KindEdit, Risk: RiskNormal, Target: env.Rel(p), RuleHint: "memory"}
	if in.Scope != "user" {
		// The user's memory lives in Terrafy's own home, not in a
		// directory of the user's: only the project file is a path to
		// check.
		a.Paths = []string{p}
	}
	switch in.Op {
	case "list":
		a.Kind, a.Summary = KindRead, "List what is remembered"
	case "forget":
		a.Summary = "Forget entries containing " + fmt.Sprintf("%q", in.Text)
	default:
		a.Summary = "Remember: " + in.Text
	}
	return a, nil
}

func (t MemoryTool) Run(ctx context.Context, env *Env, input json.RawMessage) *Result {
	var in memoryInput
	if err := Decode(input, &in); err != nil {
		return Errorf("%v", err)
	}
	if in.Scope == "user" && t.Home == "" {
		return Errorf("there is no user memory in this session")
	}
	p := t.path(env, in.Scope)
	memoryMu.Lock()
	defer memoryMu.Unlock()
	entries := ReadMemory(p)
	text := strings.Join(strings.Fields(in.Text), " ")
	switch in.Op {
	case "list":
		var b strings.Builder
		for _, scope := range []string{"project", "user"} {
			if scope == "user" && t.Home == "" {
				continue
			}
			list := ReadMemory(t.path(env, scope))
			fmt.Fprintf(&b, "%s memory (%s): %d entr%s\n", scope, env.Rel(t.path(env, scope)), len(list), map[bool]string{true: "y", false: "ies"}[len(list) == 1])
			for _, e := range list {
				b.WriteString("- " + e + "\n")
			}
		}
		return &Result{Content: strings.TrimRight(b.String(), "\n"), Summary: "memory listed"}
	case "forget":
		if text == "" {
			return Errorf("forget needs the text of the entries to remove")
		}
		var kept []string
		removed := 0
		for _, e := range entries {
			if strings.Contains(strings.ToLower(e), strings.ToLower(text)) {
				removed++
				continue
			}
			kept = append(kept, e)
		}
		if removed == 0 {
			return &Result{Content: "No entry contains that text.", Summary: "nothing forgotten"}
		}
		if err := writeMemory(p, kept); err != nil {
			return Errorf("%v", err)
		}
		return &Result{Content: fmt.Sprintf("Forgot %d entr%s.", removed, map[bool]string{true: "y", false: "ies"}[removed == 1]), Summary: "forgotten", Changed: []string{p}}
	case "remember":
		if text == "" {
			return Errorf("remember needs the text of the entry")
		}
		if len(text) > maxMemoryText {
			return Errorf("an entry is one sentence of at most %d characters", maxMemoryText)
		}
		if found := secrets.Scan(text); len(found) > 0 {
			return Errorf("refused: the entry looks like it holds a secret (%s); memory files are plain text that may be committed", found[0].Name)
		}
		for _, e := range entries {
			if strings.EqualFold(stripDate(e), text) {
				return &Result{Content: "Already remembered.", Summary: "already remembered"}
			}
		}
		entries = append(entries, text+" ("+time.Now().Format("2006-01-02")+")")
		if len(entries) > maxMemoryEntries {
			entries = entries[len(entries)-maxMemoryEntries:]
		}
		if err := writeMemory(p, entries); err != nil {
			return Errorf("%v", err)
		}
		return &Result{Content: "Remembered in " + env.Rel(p) + ". It is part of your instructions from the next session on.", Summary: "remembered", Changed: []string{p}}
	}
	return Errorf("op must be remember, list or forget")
}

// stripDate removes the " (2006-01-02)" an entry ends with.
func stripDate(e string) string {
	if i := strings.LastIndex(e, " ("); i > 0 && strings.HasSuffix(e, ")") && len(e)-i == len(" (2006-01-02)") {
		return e[:i]
	}
	return e
}
