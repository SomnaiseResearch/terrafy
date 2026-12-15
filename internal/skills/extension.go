package skills

import (
	"context"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/app"
)

type extension struct{}

func init() { app.Register(func() app.Extension { return extension{} }) }

func (extension) Name() string { return "skills" }

// Setup loads skills and registers the skill tool.
func (extension) Setup(ctx context.Context, a *app.App, in *agent.PromptInput) error {
	list, _ := Load(a.Home, a.Root, a.Trusted)
	if len(list) == 0 {
		return nil
	}
	a.Tools.Add(Tool{Skills: list})
	in.Skills = Index(list)
	return nil
}

func (extension) Close() error { return nil }
