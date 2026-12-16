package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/llm"
	"github.com/SomnaiseResearch/terrafy/internal/llm/providers"
)

func init() { extraCommands = append(extraCommands, newModelsCmd) }

func newModelsCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "models [provider]",
		Short: "List the models you can use: every provider with a key and every local server that runs",
		Long: brand.Name + " has no default model: you choose. This asks every provider that has a key (in the\n" +
			"environment or saved by " + brand.Name + ") and every local server that runs (Ollama, LM Studio, vLLM) for its\n" +
			"models, and lists them with context window and price where the provider says. Embedding, speech and\n" +
			"image models are left out, and so are models the provider marks as unable to call tools.\n" +
			"Any endpoint that speaks the OpenAI or Anthropic protocol can be added under [providers] in the configuration.",
		Example: "  terrafy models\n  terrafy models openrouter\n  terrafy -m openrouter/qwen/qwen3-coder -p \"...\"",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cwd, _ := os.Getwd()
			loaded, err := config.Load(config.Options{Cwd: cwd})
			if err != nil {
				return err
			}
			cfg := loaded.Config
			listings := providers.AvailableModels(ctx, cfg)
			_ = providers.SaveModelCache(loaded.HomeDir, listings)
			if len(args) == 1 {
				var only []providers.Listing
				for _, l := range listings {
					if l.Provider == args[0] {
						only = append(only, l)
					}
				}
				if len(only) == 0 {
					return fmt.Errorf("%s: no key or running server found for it; terrafy doctor lists the providers", args[0])
				}
				listings = only
			}
			out := cmd.OutOrStdout()
			if asJSON {
				type row struct {
					Model         string  `json:"model"`
					Name          string  `json:"name,omitempty"`
					ContextWindow int     `json:"context_window,omitempty"`
					InputPrice    float64 `json:"input_price_per_million,omitempty"`
					OutputPrice   float64 `json:"output_price_per_million,omitempty"`
				}
				rows := []row{}
				for _, l := range listings {
					for _, m := range l.Models {
						r := row{Model: m.Key(), Name: m.Name, ContextWindow: m.ContextWindow}
						if m.PriceKnown {
							r.InputPrice, r.OutputPrice = m.InputPrice, m.OutputPrice
						}
						rows = append(rows, r)
					}
				}
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(rows)
			}
			if len(listings) == 0 {
				return providers.NoModelError(ctx, cfg)
			}
			total := 0
			for _, l := range listings {
				fmt.Fprintf(out, "%s (%s)\n", l.Provider, l.Reason)
				if l.Err != nil {
					fmt.Fprintf(out, "  did not list its models: %s\n", oneLineErr(l.Err))
				}
				for _, m := range l.Models {
					mark := "  "
					if m.Key() == cfg.Model {
						mark = "* "
					}
					fmt.Fprintf(out, "%s%-48s %s\n", mark, m.Key(), describeModel(m))
					total++
				}
			}
			fmt.Fprintf(out, "\n%d model(s). Choose one with --model <provider/model> or /model, and keep it with model = \"...\" in %s.\n", total, config.UserConfigHint())
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the models as JSON")
	return cmd
}

// describeModel is the name, context window and price of a model, as far
// as they are known.
func describeModel(m llm.ModelInfo) string {
	var parts []string
	if m.Name != "" && m.Name != m.ID {
		parts = append(parts, m.Name)
	}
	if m.ContextWindow > 0 {
		parts = append(parts, fmt.Sprintf("%dk context", m.ContextWindow/1000))
	}
	if m.PriceKnown {
		parts = append(parts, fmt.Sprintf("$%g / $%g per million tokens", round2(m.InputPrice), round2(m.OutputPrice)))
	}
	return strings.Join(parts, ", ")
}

func round2(v float64) float64 { return float64(int(v*100+0.5)) / 100 }

func oneLineErr(err error) string {
	s := strings.Join(strings.Fields(err.Error()), " ")
	if len(s) > 160 {
		s = s[:160] + "..."
	}
	return s
}
