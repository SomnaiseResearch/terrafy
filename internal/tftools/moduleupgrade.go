package tftools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/textsafe"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// ModuleUpgradeTool shows what upgrading registry modules does to the code
// that calls them.
type ModuleUpgradeTool struct{ E *Engine }

func (ModuleUpgradeTool) Name() string { return "tf_module_upgrade" }
func (ModuleUpgradeTool) Description() string {
	return "Upgrade registry modules with their consequences known. Without module, it lists every registry module call " +
		"with the version in use, the newest release and how many major versions it is behind. With module (the call's name) " +
		"it compares the module's interface in the version in use with the target version (to; default the newest) and names, " +
		"with file and line: inputs the call sets that are removed or change type, new required inputs, outputs the code reads " +
		"that are removed, defaults the call relies on that change (silent behavior changes), and provider requirements the " +
		"lock file does not meet; with the breaking changes from the module's changelog in between. It changes nothing: make " +
		"the changes, raise the version constraint, and the quality gate's virtual plan shows what the upgrade does to " +
		"existing objects."
}
func (ModuleUpgradeTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string","description":"Module that calls the module; default the project (overview of all calls)"},
"module":{"type":"string","description":"Name of the module call to upgrade; empty for the overview"},
"to":{"type":"string","description":"Target version; default the newest release"}},
"additionalProperties":false}`)
}
func (ModuleUpgradeTool) Kind() tools.Kind { return tools.KindNetwork }
func (t ModuleUpgradeTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in moduleUpgradeInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	summary := "List outdated registry modules"
	if in.Module != "" {
		summary = "Compare module " + in.Module + " with " + orNewest(in.To)
	}
	// Public registry and changelog reads, as tf_registry does: no
	// credentials, nothing of the project leaves but module names.
	return tools.Action{Tool: "tf_module_upgrade", Kind: tools.KindNetwork, Risk: tools.RiskSafe, Summary: summary, RuleHint: "tf_module_upgrade",
		Reasons: []string{"reads module versions and interfaces from the Terraform registry, and the module's changelog from GitHub"}}, nil
}

type moduleUpgradeInput struct {
	Dir    string `json:"dir"`
	Module string `json:"module"`
	To     string `json:"to"`
}

func orNewest(v string) string {
	if v == "" {
		return "the newest release"
	}
	return v
}

func (t ModuleUpgradeTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in moduleUpgradeInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	if in.Module == "" {
		dir, inside := env.Resolve(in.Dir)
		if !inside {
			return tools.Errorf("%s is outside the project", env.Rel(dir))
		}
		ws, err := terraform.Scan(dir)
		if err != nil {
			return tools.Errorf("%v", err)
		}
		list := terraform.OutdatedModules(ctx, t.E.Registry, ws)
		if len(list) == 0 {
			return &tools.Result{Content: "No registry module calls here.", Summary: "no registry modules"}
		}
		var b strings.Builder
		behind := 0
		for _, o := range list {
			mark := "up to date"
			if o.Current != o.Newest {
				mark = "newest " + o.Newest
				if o.Majors > 0 {
					mark += fmt.Sprintf(", %d major version(s) behind", o.Majors)
				}
				behind++
			}
			fmt.Fprintf(&b, "%s: module %q (%s) %s in use", orRoot(o.Module), o.Call, o.Source, orNone(o.Current))
			if o.Constraint != "" {
				fmt.Fprintf(&b, " (constraint %s)", o.Constraint)
			}
			b.WriteString(", " + mark + "\n")
		}
		if behind > 0 {
			b.WriteString("\nCompare one with module=<call name> (and dir=<module>) before you raise its version.")
		}
		return &tools.Result{Content: env.Limit(b.String()), Summary: fmt.Sprintf("%d of %d behind", behind, len(list))}
	}
	dir, m, err := t.E.ModuleDir(env, in.Dir)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	var call *terraform.ModuleCall
	for i := range m.ModuleCalls {
		if m.ModuleCalls[i].Name == in.Module {
			call = &m.ModuleCalls[i]
		}
	}
	if call == nil {
		return tools.Errorf("%s has no module call %q", env.Rel(dir), in.Module)
	}
	up, err := terraform.PlanModuleUpgrade(ctx, t.E.Registry, m, *call, in.To, fetchURL)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Module %q (%s) at %s:%d, from %s to %s.\n", up.Call, up.Source, env.Rel(filepath.Join(dir, up.File)), up.Line, up.From, up.To)
	if up.From == up.To {
		b.WriteString("It is on that version already.\n")
	}
	section := func(title string, items []terraform.UpgradeItem) {
		if len(items) == 0 {
			return
		}
		b.WriteString("\n" + title + ":\n")
		for _, it := range items {
			line := fmt.Sprintf("- %s %s: %s", it.Kind, it.Name, it.Detail)
			if it.Where != "" {
				line += " (" + it.Where + ")"
			}
			b.WriteString(line + "\n")
		}
	}
	section("Breaks the calling code", up.Breaking)
	section("Changes what the module does or offers", up.Changes)
	if len(up.Providers) > 0 {
		b.WriteString("\nProvider requirements:\n- " + strings.Join(up.Providers, "\n- ") + "\n")
	}
	if up.Changelog != "" {
		b.WriteString("\nBreaking changes the changelog names between the versions:\n" + up.Changelog + "\n")
	}
	if up.Compare != "" {
		b.WriteString("\nAll changes: " + up.Compare + "\n")
	}
	if len(up.Breaking) == 0 {
		b.WriteString("\nNothing in the calling code breaks. Raise the version, then check what the gate's virtual plan says the upgrade does to existing objects.")
	} else {
		b.WriteString("\nFix the items that break, raise the version, then check the gate's virtual plan for replacements and destroys.")
	}
	// Input descriptions and the changelog are the module authors' text.
	shown, _ := textsafe.Reveal(textsafe.StripHidden(b.String()))
	return &tools.Result{Content: env.Limit(shown), Summary: fmt.Sprintf("%s → %s: %d breaking, %d changes", up.From, up.To, len(up.Breaking), len(up.Changes))}
}

func orRoot(rel string) string {
	if rel == "" || rel == "." {
		return "root module"
	}
	return rel
}

func orNone(s string) string {
	if s == "" {
		return "(unknown)"
	}
	return s
}

// fetchURL reads a public file (a module's changelog), with a limit.
func fetchURL(ctx context.Context, url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, 4<<20))
}
