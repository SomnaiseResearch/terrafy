package tftools

import (
	"context"
	"fmt"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"io/fs"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/app"
	"github.com/SomnaiseResearch/terrafy/internal/scan"
)

func hclStartPos() hcl.Pos { return hcl.Pos{Line: 1, Column: 1, Byte: 0} }

type extension struct{ e *Engine }

func init() {
	app.Register(func() app.Extension { return &extension{} })
}

func (x *extension) Name() string { return "terraform" }

// Setup registers the Terraform tools, the post-write checks, the quality
// gate and the workspace map.
func (x *extension) Setup(ctx context.Context, a *app.App, in *agent.PromptInput) error {
	e := NewEngine(a.Root, a.Home, a.Cfg, a.Facts.Terraform)
	// Commands of the Terraform tools see the same extra environment as the
	// shell (for example a local emulator's endpoint in evaluations).
	e.Runner.Env = append(e.Runner.Env, a.Env.ExtraEnv...)
	e.Target = a.Target
	x.e = e
	gate := &Gate{E: e, Env: a.Env}
	a.Tools.Add(MapTool{e})
	a.Tools.Add(ModuleDocsTool{e})
	a.Tools.Add(SchemaTool{e})
	a.Tools.Add(UpgradeTool{e})
	a.Tools.Add(PinTool{e})
	a.Tools.Add(EvalTool{e})
	a.Tools.Add(ModuleUpgradeTool{e})
	a.Tools.Add(QueryTool{e})
	a.Tools.Add(NamesTool{e})
	a.Tools.Add(EnvsTool{e})
	a.Tools.Add(DocsTool{e})
	a.Tools.Add(SearchTool{e})
	a.Tools.Add(PlanCompareTool{e})
	a.Tools.Add(PolicyTestTool{e})
	a.Tools.Add(IAMSimulateTool{e})
	a.Tools.Add(RegistryTool{e})
	a.Tools.Add(InitTool{e})
	a.Tools.Add(ValidateTool{e})
	a.Tools.Add(FmtTool{e})
	a.Tools.Add(PlanTool{e})
	a.Tools.Add(PlanExplainTool{e})
	a.Tools.Add(DiffTool{e})
	a.Tools.Add(SplitTool{e})
	a.Tools.Add(ExtractTool{e})
	a.Tools.Add(RenameTool{e})
	a.Tools.Add(StateTool{e})
	a.Tools.Add(WriteOnlyTool{e})
	a.Tools.Add(TestTool{e})
	a.Tools.Add(MocksTool{e})
	a.Tools.Add(MutateTool{e})
	a.Tools.Add(ScanTool{e})
	a.Tools.Add(CheckTool{gate})
	a.Tools.Add(ApplyTool{e})
	a.Tools.Add(SandboxApplyTool{e})
	a.Tools.Add(RehearseTool{e})
	a.Tools.Add(SandboxTool{e})
	a.Tools.Add(CloudTool{e})
	a.Tools.Add(ImportDiscoverTool{e})
	a.Tools.Add(IAMActionsTool{e})
	a.Env.PostWrite = e.PostWrite
	a.SetGate(gate)
	a.Facts.Scanners = scan.Installed()
	in.Credentials = CredentialsLine()
	in.Standards = append(StandardsLines(e.Cfg.Standards), BudgetLines(e.Cfg.Cost)...)
	in.MainCloud = CloudName(a.Cfg.Cloud.Main)
	ws := e.Workspace()
	in.Decisions = decisionRecords(a.Root, 20)
	if len(ws.Modules) > 0 {
		in.WorkspaceMap = ws.Map(a.Cfg.Context.MapBudget)
		in.Conventions = terraform.LearnConventions(ws).Lines
	} else {
		in.WorkspaceMap = "No Terraform files in this project yet."
	}
	if note := terragruntNote(a.Root); note != "" {
		in.WorkspaceMap += "\n" + note
	}
	if note := remoteRunNote(ws); note != "" {
		in.WorkspaceMap += "\n" + note
	}
	return nil
}

// terragruntNote tells the agent how to work in a Terragrunt repository:
// units are planned with terragrunt, and the tf_* tools and the gate work
// on the Terraform modules the units use.
func terragruntNote(root string) string {
	var units []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".terraform", ".terragrunt-cache", "node_modules", "vendor", ".terrafy":
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == "terragrunt.hcl" || d.Name() == "terragrunt.stack.hcl" {
			if rel, err := filepath.Rel(root, path); err == nil {
				units = append(units, filepath.ToSlash(rel))
			}
		}
		return nil
	})
	if len(units) == 0 {
		return ""
	}
	installed := "not installed here, so units cannot be planned in this environment"
	if _, err := exec.LookPath("terragrunt"); err == nil {
		installed = "installed"
	}
	sort.Strings(units)
	shown := units
	if len(shown) > 8 {
		shown = append(append([]string{}, shown[:8]...), fmt.Sprintf("and %d more", len(units)-8))
	}
	return fmt.Sprintf("Terragrunt: %d file(s) (%s). tf_plan and tf_validate on a unit directory run terragrunt there "+
		"(terragrunt is %s; never apply); the quality gate checks the syntax of changed terragrunt.hcl files and the Terraform "+
		"modules the units use. Change inputs in terragrunt.hcl, and code in the modules.",
		len(units), strings.Join(shown, ", "), installed)
}

func (x *extension) Close() error { return nil }

// EngineOf returns the engine of a session (for commands and the UI).
func EngineOf(a *app.App) *Engine {
	return NewEngine(a.Root, a.Home, a.Cfg, a.Facts.Terraform)
}

// remoteRunNote explains modules whose runs happen in HCP Terraform or
// Terraform Enterprise (a cloud block or the remote backend).
func remoteRunNote(ws *terraform.Workspace) string {
	var dirs []string
	for _, m := range ws.Modules {
		if m.Backend == "cloud" || m.Backend == "remote" {
			dirs = append(dirs, m.Rel)
		}
	}
	if len(dirs) == 0 {
		return ""
	}
	sort.Strings(dirs)
	return fmt.Sprintf("HCP Terraform: %s run in HCP Terraform or Terraform Enterprise (cloud block or remote backend). "+
		"tf_plan there starts a speculative remote run with the user's terraform login credentials, its variables live in the "+
		"workspace, and applies happen in HCP Terraform, never from here. The quality gate's checks run locally as usual.",
		strings.Join(dirs, ", "))
}
