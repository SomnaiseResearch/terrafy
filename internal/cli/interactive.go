package cli

import (
	"context"

	"github.com/SomnaiseResearch/terra/internal/tui"
	"github.com/SomnaiseResearch/terra/internal/ui"
)

// runInteractive starts the terminal interface.
func runInteractive(ctx context.Context, f *rootFlags, prompt string) error {
	if f.theme != "" {
		ui.SetTheme(f.theme)
	}
	return tui.Run(ctx, appOptions(f, true), prompt)
}
