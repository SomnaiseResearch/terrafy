package tftools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/textsafe"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// QueryTool asks the deployed infrastructure: the objects the states of
// the root modules hold, filtered and with the attributes asked for.
type QueryTool struct{ E *Engine }

func (QueryTool) Name() string { return "tf_query" }
func (QueryTool) Description() string {
	return "Ask what is deployed, from the state of every root module (or the dirs given), not from the code: which security " +
		"groups allow 0.0.0.0/0, which buckets have no versioning, which instance types run, which objects carry a tag. Filter " +
		"by type (glob: aws_security_group*), address (glob: module.network.*), contains (objects with an attribute value that " +
		"contains the text, such as 0.0.0.0/0), and pick attributes as paths (tags.Name, ingress.*.cidr_blocks). Values the " +
		"state marks sensitive show as (sensitive) and never match. Local states are read directly; remote=true also pulls the " +
		"states of root modules with a remote backend, with the user's credentials (read-only)."
}
func (QueryTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dirs":{"type":"array","items":{"type":"string"},"description":"Root modules; default every root module with a state"},
"type":{"type":"string","description":"Resource type or glob, e.g. aws_s3_bucket or aws_security_group*"},
"address":{"type":"string","description":"Address glob, e.g. module.network.*"},
"attributes":{"type":"array","items":{"type":"string"},"description":"Attribute paths to show, e.g. tags.Name, ingress.*.cidr_blocks; default all top-level attributes"},
"contains":{"type":"string","description":"Keep objects with an attribute value containing this text"},
"data":{"type":"boolean","description":"Include data sources"},
"remote":{"type":"boolean","description":"Also pull remote states (needs credentials for the backend)"},
"workspace":{"type":"string","description":"CLI workspace whose state to read; default the selected one"}},
"additionalProperties":false}`)
}
func (QueryTool) Kind() tools.Kind { return tools.KindRead }
func (t QueryTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in queryInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	// Local states are read through the mask, which shows no more than
	// the code and the variable files do: no approval. A remote state
	// needs the user's credentials.
	a := tools.Action{Tool: "tf_query", Kind: tools.KindRead, Risk: tools.RiskSafe, Summary: "Query the deployed objects", RuleHint: "tf_query",
		Reasons: []string{"reads local Terraform states, with secret values masked"}}
	if in.Remote {
		a.Kind, a.Risk = tools.KindExecute, tools.RiskNormal
		a.Reasons = append(a.Reasons, "pulls remote states with your credentials (read-only)")
	}
	return a, nil
}

type queryInput struct {
	Dirs       []string `json:"dirs"`
	Type       string   `json:"type"`
	Address    string   `json:"address"`
	Attributes []string `json:"attributes"`
	Contains   string   `json:"contains"`
	Data       bool     `json:"data"`
	Remote     bool     `json:"remote"`
	Workspace  string   `json:"workspace"`
}

func (t QueryTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in queryInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	if in.Workspace != "" && (strings.ContainsAny(in.Workspace, `/\`) || in.Workspace == "." || in.Workspace == "..") {
		return tools.Errorf("%q is not a workspace name", in.Workspace)
	}
	var dirs []string
	if len(in.Dirs) > 0 {
		for _, d := range in.Dirs {
			abs, inside := env.Resolve(d)
			if !inside {
				return tools.Errorf("%s is outside the project", d)
			}
			dirs = append(dirs, abs)
		}
	} else {
		for _, m := range t.E.Workspace().Modules {
			if m.Root {
				dirs = append(dirs, m.Dir)
			}
		}
	}
	ws := t.E.Workspace()
	opts := terraform.QueryOptions{Type: in.Type, Address: in.Address, Attributes: in.Attributes, Contains: in.Contains, Data: in.Data}
	var b strings.Builder
	total, roots := 0, 0
	var skipped []string
	for _, dir := range dirs {
		statePath, cleanup, why := t.stateOf(ctx, dir, in.Remote, in.Workspace)
		if statePath == "" {
			if why != "" {
				skipped = append(skipped, env.Rel(dir)+" ("+why+")")
			}
			continue
		}
		var loaded map[string]terraform.Loaded
		if m, err := terraform.ScanModule(dir); err == nil {
			loaded = t.E.Schemas.Cached(m)
		}
		hits, err := terraform.QueryState(statePath, opts, loaded)
		cleanup()
		if err != nil {
			skipped = append(skipped, env.Rel(dir)+" ("+err.Error()+")")
			continue
		}
		roots++
		if len(hits) == 0 {
			continue
		}
		total += len(hits)
		fmt.Fprintf(&b, "%s: %d object(s)\n", rootName(env.Rel(dir)), len(hits))
		for i, h := range hits {
			if i == 200 {
				fmt.Fprintf(&b, "  ... and %d more; narrow the query\n", len(hits)-200)
				break
			}
			attrs, _ := json.Marshal(h.Attributes)
			line := string(attrs)
			if len(line) > 600 {
				line = line[:600] + "...}"
			}
			matched := ""
			if len(h.Matched) > 0 {
				matched = " (matches in " + strings.Join(h.Matched, ", ") + ")"
			}
			at := ""
			if loc, ok := terraform.Locate(ws, dir, h.Address); ok {
				if loc.File != "" {
					at = " at " + loc.String()
				} else {
					at = " in " + loc.String()
				}
			}
			fmt.Fprintf(&b, "  %s%s%s %s\n", h.Address, at, matched, line)
		}
	}
	if len(skipped) > 0 {
		fmt.Fprintf(&b, "\nNot read: %s.", strings.Join(skipped, "; "))
	}
	if roots == 0 && len(skipped) == 0 {
		return &tools.Result{Content: "No root module here has a state to read.", Summary: "no state"}
	}
	if total == 0 {
		b.WriteString(fmt.Sprintf("\nNo deployed object matches (%d state(s) read).", roots))
	}
	// State values come from the cloud and anyone who can tag a resource:
	// invisible characters in them are shown, not passed on.
	shown, _ := textsafe.Reveal(strings.TrimSpace(b.String()))
	return &tools.Result{Content: env.Limit(shown), Summary: fmt.Sprintf("%d object(s) in %d state(s)", total, roots)}
}

func rootName(rel string) string {
	if rel == "." || rel == "" {
		return "root module"
	}
	return rel
}

// stateOf finds the state of a root module in a workspace (default the
// selected one): its local state file, or with remote its pulled state in
// a private temporary file.
func (t QueryTool) stateOf(ctx context.Context, dir string, remote bool, workspace string) (string, func(), string) {
	none := func() {}
	if workspace == "" {
		workspace = terraform.CurrentWorkspace(dir)
	}
	if !remoteBackend(dir) {
		p, ok := terraform.LocalState(dir)
		if workspace != "default" {
			p = filepath.Join(dir, "terraform.tfstate.d", workspace, "terraform.tfstate")
			info, err := os.Stat(p)
			ok = err == nil && info.Size() > 0
		}
		if ok {
			return p, none, ""
		}
		return "", none, ""
	}
	if !remote {
		return "", none, "remote backend; pass remote=true to pull it"
	}
	if t.E.Runner.Bin == nil {
		return "", none, "no terraform to pull the remote state"
	}
	var env []string
	if workspace != "default" {
		env = []string{"TF_WORKSPACE=" + workspace}
	}
	out, err := t.E.Runner.Run(ctx, dir, []string{"state", "pull"}, terraform.RunOptions{Env: env})
	if err != nil || out.ExitCode != 0 || strings.TrimSpace(out.Stdout) == "" {
		return "", none, "the remote state could not be pulled (init or credentials)"
	}
	f, err := os.CreateTemp("", "terrafy-query-*.json")
	if err != nil {
		return "", none, err.Error()
	}
	_, werr := f.WriteString(out.Stdout)
	f.Close()
	if werr != nil {
		os.Remove(f.Name())
		return "", none, werr.Error()
	}
	return f.Name(), func() { os.Remove(f.Name()) }, ""
}
