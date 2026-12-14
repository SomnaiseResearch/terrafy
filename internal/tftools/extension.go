package tftools

import (
	"context"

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
	return nil
}

func (x *extension) Close() error { return nil }

// EngineOf returns the engine of a session (for commands and the UI).
func EngineOf(a *app.App) *Engine {
	return NewEngine(a.Root, a.Home, a.Cfg, a.Facts.Terraform)
}
