package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/SomnaiseResearch/terrafy/internal/textsafe"
)

// skipDirs are never descended into by search tools.
var skipDirs = map[string]bool{
	".git": true, ".terraform": true, "node_modules": true, ".terragrunt-cache": true,
	".venv": true, "vendor": true, "__pycache__": true, ".idea": true,
}

// GlobTool finds files by pattern.
type GlobTool struct{}

func (GlobTool) Name() string { return "glob" }
func (GlobTool) Description() string {
	return "Find files by glob pattern, e.g. \"**/*.tf\" or \"modules/*/variables.tf\". Results are sorted by modification time, newest first. " +
		".git, .terraform and node_modules are skipped."
}
func (GlobTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"pattern":{"type":"string","description":"Glob pattern (supports **)"},
"path":{"type":"string","description":"Directory to search in (default: working directory)"}},
"required":["pattern"],"additionalProperties":false}`)
}
func (GlobTool) Kind() Kind         { return KindRead }
func (GlobTool) ParallelSafe() bool { return true }

type globInput struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
}

func (GlobTool) Describe(env *Env, input json.RawMessage) (Action, error) {
	var in globInput
	if err := Decode(input, &in); err != nil {
		return Action{}, err
	}
	abs, inside := env.Resolve(in.Path)
	a := Action{Tool: "glob", Kind: KindRead, Risk: RiskSafe, Summary: "Find " + in.Pattern, Target: env.Rel(abs)}
	if !inside {
		a.Risk = RiskNormal
		a.Reasons = []string{"outside the project"}
		a.Outside = []string{abs}
	}
	return a, nil
}

func (GlobTool) Run(ctx context.Context, env *Env, input json.RawMessage) *Result {
	var in globInput
	if err := Decode(input, &in); err != nil {
		return Errorf("%v", err)
	}
	if !doublestar.ValidatePattern(in.Pattern) {
		return Errorf("invalid glob pattern %q", in.Pattern)
	}
	base, _ := env.Resolve(in.Path)
	type hit struct {
		path string
		mod  time.Time
	}
	var hits []hit
	err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			if path != base && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(base, path)
		if ok, _ := doublestar.Match(in.Pattern, filepath.ToSlash(rel)); ok {
			info, _ := d.Info()
			h := hit{path: path}
			if info != nil {
				h.mod = info.ModTime()
			}
			hits = append(hits, h)
		}
		return nil
	})
	if err != nil && ctx.Err() != nil {
		return Errorf("cancelled")
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].mod.After(hits[j].mod) })
	if len(hits) == 0 {
		return &Result{Content: "No files found.", Summary: "No files match " + in.Pattern}
	}
	var b strings.Builder
	const maxHits = 500
	for i, h := range hits {
		if i == maxHits {
			fmt.Fprintf(&b, "[%d more files not shown; narrow the pattern]\n", len(hits)-maxHits)
			break
		}
		b.WriteString(env.Rel(h.path))
		b.WriteByte('\n')
	}
	return &Result{Content: b.String(), Summary: fmt.Sprintf("%d files match %s", len(hits), in.Pattern)}
}

// GrepTool searches file contents.
type GrepTool struct{}

func (GrepTool) Name() string { return "grep" }
func (GrepTool) Description() string {
	return "Search file contents with a regular expression (RE2 syntax). Uses ripgrep when installed. " +
		"output_mode: \"content\" (matching lines, default), \"files\" (file names only) or \"count\"."
}
func (GrepTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"pattern":{"type":"string","description":"Regular expression"},
"path":{"type":"string","description":"File or directory (default: working directory)"},
"glob":{"type":"string","description":"Only search files matching this glob, e.g. \"*.tf\""},
"ignore_case":{"type":"boolean"},
"context":{"type":"integer","description":"Lines of context around matches"},
"output_mode":{"type":"string","enum":["content","files","count"]}},
"required":["pattern"],"additionalProperties":false}`)
}
func (GrepTool) Kind() Kind         { return KindRead }
func (GrepTool) ParallelSafe() bool { return true }

type grepInput struct {
	Pattern    string `json:"pattern"`
	Path       string `json:"path"`
	Glob       string `json:"glob"`
	IgnoreCase bool   `json:"ignore_case"`
	Context    int    `json:"context"`
	OutputMode string `json:"output_mode"`
}

func (GrepTool) Describe(env *Env, input json.RawMessage) (Action, error) {
	var in grepInput
	if err := Decode(input, &in); err != nil {
		return Action{}, err
	}
	abs, inside := env.Resolve(in.Path)
	a := Action{Tool: "grep", Kind: KindRead, Risk: RiskSafe, Summary: "Search " + in.Pattern, Target: env.Rel(abs)}
	if !inside {
		a.Risk = RiskNormal
		a.Reasons = []string{"outside the project"}
		a.Outside = []string{abs}
	}
	return a, nil
}

func (GrepTool) Run(ctx context.Context, env *Env, input json.RawMessage) *Result {
	var in grepInput
	if err := Decode(input, &in); err != nil {
		return Errorf("%v", err)
	}
	base, _ := env.Resolve(in.Path)
	if in.OutputMode == "" {
		in.OutputMode = "content"
	}
	if rg, err := exec.LookPath("rg"); err == nil {
		return grepRipgrep(ctx, env, rg, base, in)
	}
	return grepNative(ctx, env, base, in)
}

func grepRipgrep(ctx context.Context, env *Env, rg, base string, in grepInput) *Result {
	args := []string{"--no-heading", "--color=never", "--max-columns=500", "--glob=!.terraform", "--glob=!.git"}
	switch in.OutputMode {
	case "files":
		args = append(args, "--files-with-matches")
	case "count":
		args = append(args, "--count")
	default:
		args = append(args, "--line-number")
		if in.Context > 0 {
			args = append(args, fmt.Sprintf("--context=%d", in.Context))
		}
	}
	if in.IgnoreCase {
		args = append(args, "--ignore-case")
	}
	if in.Glob != "" {
		args = append(args, "--glob="+in.Glob)
	}
	args = append(args, "--regexp", in.Pattern, base)
	cmd := exec.CommandContext(ctx, rg, args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 1 {
			return &Result{Content: "No matches.", Summary: "No matches for " + in.Pattern}
		}
		if errb.Len() > 0 {
			return Errorf("grep: %s", strings.TrimSpace(errb.String()))
		}
		return Errorf("grep: %v", err)
	}
	raw := hideProtectedLines(env, out.String()) // paths are still absolute here
	text := strings.ReplaceAll(raw, base+string(filepath.Separator), "")
	if base != env.Root {
		text = strings.ReplaceAll(raw, env.Root+string(filepath.Separator), "")
	}
	n := strings.Count(text, "\n")
	if revealedText, k := textsafe.Reveal(text); k > 0 {
		text = revealedText + hiddenWarning(k)
	}
	return &Result{Content: env.Limit(text), Summary: fmt.Sprintf("%d result lines for %s", n, in.Pattern)}
}

func grepNative(ctx context.Context, env *Env, base string, in grepInput) *Result {
	pat := in.Pattern
	if in.IgnoreCase {
		pat = "(?i)" + pat
	}
	re, err := regexp.Compile(pat)
	if err != nil {
		return Errorf("invalid regular expression: %v", err)
	}
	var b strings.Builder
	matches := 0
	walkErr := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			if path != base && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if env.Protected != nil && env.Protected(path) {
			return nil // state, credentials and keys are not searched
		}
		if in.Glob != "" {
			if ok, _ := doublestar.Match(in.Glob, d.Name()); !ok {
				if ok2, _ := doublestar.Match(in.Glob, filepath.ToSlash(env.Rel(path))); !ok2 {
					return nil
				}
			}
		}
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
		count, line := 0, 0
		for sc.Scan() {
			line++
			t := sc.Text()
			if strings.IndexByte(t, 0) >= 0 {
				return nil // binary
			}
			if re.MatchString(t) {
				count++
				matches++
				if in.OutputMode == "content" {
					if len(t) > 500 {
						t = t[:500]
					}
					fmt.Fprintf(&b, "%s:%d:%s\n", env.Rel(path), line, t)
				}
			}
		}
		if count > 0 {
			switch in.OutputMode {
			case "files":
				fmt.Fprintf(&b, "%s\n", env.Rel(path))
			case "count":
				fmt.Fprintf(&b, "%s:%d\n", env.Rel(path), count)
			}
		}
		if b.Len() > 200000 {
			return errStop
		}
		return nil
	})
	if walkErr != nil && ctx.Err() != nil {
		return Errorf("cancelled")
	}
	if matches == 0 {
		return &Result{Content: "No matches.", Summary: "No matches for " + in.Pattern}
	}
	return &Result{Content: env.Limit(b.String()), Summary: fmt.Sprintf("%d matches for %s", matches, in.Pattern)}
}

// LsTool lists a directory tree.
type LsTool struct{}

func (LsTool) Name() string { return "ls" }
func (LsTool) Description() string {
	return "List a directory as a tree (two levels by default). Skips .git, .terraform and node_modules."
}
func (LsTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"path":{"type":"string","description":"Directory (default: working directory)"},
"depth":{"type":"integer","description":"Levels to descend (default 2, max 6)"}},
"additionalProperties":false}`)
}
func (LsTool) Kind() Kind         { return KindRead }
func (LsTool) ParallelSafe() bool { return true }

type lsInput struct {
	Path  string `json:"path"`
	Depth int    `json:"depth"`
}

func (LsTool) Describe(env *Env, input json.RawMessage) (Action, error) {
	var in lsInput
	if err := Decode(input, &in); err != nil {
		return Action{}, err
	}
	abs, inside := env.Resolve(in.Path)
	a := Action{Tool: "ls", Kind: KindRead, Risk: RiskSafe, Summary: "List " + env.Rel(abs), Target: env.Rel(abs)}
	if !inside {
		a.Risk = RiskNormal
		a.Reasons = []string{"outside the project"}
		a.Outside = []string{abs}
	}
	return a, nil
}

func (LsTool) Run(ctx context.Context, env *Env, input json.RawMessage) *Result {
	var in lsInput
	if err := Decode(input, &in); err != nil {
		return Errorf("%v", err)
	}
	depth := in.Depth
	if depth <= 0 {
		depth = 2
	}
	depth = min(depth, 6)
	base, _ := env.Resolve(in.Path)
	var b strings.Builder
	b.WriteString(env.Rel(base) + "/\n")
	count := 0
	var walk func(dir, prefix string, level int)
	walk = func(dir, prefix string, level int) {
		entries, err := os.ReadDir(dir)
		if err != nil || count > 1000 {
			return
		}
		var shown []fs.DirEntry
		for _, e := range entries {
			if e.IsDir() && skipDirs[e.Name()] {
				continue
			}
			if e.Name() == ".DS_Store" {
				continue
			}
			shown = append(shown, e)
		}
		for i, e := range shown {
			count++
			connector, next := "├── ", "│   "
			if i == len(shown)-1 {
				connector, next = "└── ", "    "
			}
			name := e.Name()
			if e.IsDir() {
				name += "/"
			}
			b.WriteString(prefix + connector + name + "\n")
			if e.IsDir() && level < depth {
				walk(filepath.Join(dir, e.Name()), prefix+next, level+1)
			}
		}
	}
	walk(base, "", 1)
	return &Result{Content: env.Limit(b.String()), Summary: fmt.Sprintf("Listed %s (%d entries)", env.Rel(base), count)}
}
