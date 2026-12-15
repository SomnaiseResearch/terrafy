package tftools

import (
	"context"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"

	"github.com/SomnaiseResearch/terra/internal/agent"
	"github.com/SomnaiseResearch/terra/internal/app"
	"github.com/SomnaiseResearch/terra/internal/scan"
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
	e.Target = a.Target
	x.e = e
	gate := &Gate{E: e, Env: a.Env}
	a.Tools.Add(MapTool{e})
	a.Tools.Add(SchemaTool{e})
	a.Tools.Add(DocsTool{e})
	a.Tools.Add(RegistryTool{e})
	a.Tools.Add(InitTool{e})
	a.Tools.Add(ValidateTool{e})
	a.Tools.Add(FmtTool{e})
	a.Tools.Add(PlanTool{e})
	a.Tools.Add(StateTool{e})
	a.Tools.Add(TestTool{e})
	a.Tools.Add(ScanTool{e})
	a.Tools.Add(CheckTool{gate})
	a.Tools.Add(ApplyTool{e})
	a.Tools.Add(SandboxApplyTool{e})
	a.Tools.Add(SandboxTool{e})
	a.Tools.Add(CloudTool{e})
	a.Env.PostWrite = e.PostWrite
	a.SetGate(gate)
	a.Facts.Scanners = scan.Installed()
	in.Credentials = CredentialsLine()
	ws := e.Workspace()
	if len(ws.Modules) > 0 {
		in.WorkspaceMap = ws.Map(a.Cfg.Context.MapBudget)
	} else {
		in.WorkspaceMap = "No Terraform files in this project yet."
	}
	if note := terragruntNote(a.Root); note != "" {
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
	return fmt.Sprintf("Terragrunt: %d file(s) (%s). Units are planned and validated with terragrunt in their directory "+
		"(terragrunt plan; terragrunt run --all plan for many; never apply), and terragrunt is %s. The tf_* tools and the quality gate "+
		"work on the Terraform modules the units use; change inputs in terragrunt.hcl, and code in the modules.",
		len(units), strings.Join(shown, ", "), installed)
}

func (x *extension) Close() error { return nil }

// EngineOf returns the engine of a session (for commands and the UI).
func EngineOf(a *app.App) *Engine {
	return NewEngine(a.Root, a.Home, a.Cfg, a.Facts.Terraform)
}
