package cli

import (
	"context"
	"fmt"
	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/llm/providers"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/SomnaiseResearch/terrafy/internal/eval"
)

func init() { extraCommands = append(extraCommands, newEvalCmd) }

func newEvalCmd() *cobra.Command {
	var tasksDir, model, effort, out, only, deploy, agentsFile string
	var variants []string
	var runs, parallel, maxTurns int
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "eval",
		Short: "Measure the agent on Terraform tasks (syntax, validate, intent, security)",
		Long: "Runs every task in --tasks with each variant: full is Terrafy, bare is a general coding agent with the same model\n" +
			"but without the Terraform engine. Every run gets a fresh workspace; results go to --out as JSONL and Markdown.\n" +
			"Model calls cost money.",
		RunE: func(cmd *cobra.Command, args []string) error {
			tasks, err := eval.LoadTasks(tasksDir)
			if err != nil {
				return err
			}
			if only != "" {
				keep := map[string]bool{}
				for _, id := range strings.Split(only, ",") {
					keep[strings.TrimSpace(id)] = true
				}
				var sel []eval.Task
				for _, t := range tasks {
					if keep[t.ID] || keep[t.Cloud] || keep[t.Kind] {
						sel = append(sel, t)
					}
				}
				tasks = sel
			}
			if len(tasks) == 0 {
				return fmt.Errorf("no tasks selected")
			}
			external, err := externalAgents(variants, agentsFile)
			if err != nil {
				return err
			}
			if model == "" {
				cwd, _ := os.Getwd()
				loaded, err := config.Load(config.Options{Cwd: cwd})
				if err != nil {
					return err
				}
				if model = loaded.Config.Model; model == "" {
					return providers.NoModelError(cmd.Context(), loaded.Config)
				}
			}
			started := time.Now()
			if out == "" {
				out = filepath.Join("evals", "results", started.Format("20060102-150405"))
			}
			work := filepath.Join(os.TempDir(), "terrafy-eval-"+started.Format("20060102-150405"))
			if err := os.MkdirAll(out, 0o755); err != nil {
				return err
			}
			fmt.Fprintf(os.Stderr, "%d tasks x %d variants x %d runs, model %s, workspaces in %s\n", len(tasks), len(variants), runs, model, work)
			ctx, cancel := context.WithCancel(cmd.Context())
			defer cancel()
			results, err := eval.Run(ctx, eval.Options{
				Tasks: tasks, Variants: variants, Model: model, Effort: effort, Runs: runs, Parallel: parallel,
				MaxTurns: maxTurns, Timeout: timeout, WorkDir: work, DeployEngine: deploy, External: external,
				Progress: func(s string) { fmt.Fprintln(os.Stderr, s) },
			})
			if werr := eval.WriteJSONL(filepath.Join(out, "results.jsonl"), results); werr != nil {
				return werr
			}
			report := eval.Markdown(results, model, started)
			if werr := os.WriteFile(filepath.Join(out, "report.md"), []byte(report), 0o644); werr != nil {
				return werr
			}
			fmt.Println(report)
			fmt.Fprintf(os.Stderr, "results: %s\n", out)
			return err
		},
	}
	cmd.Flags().StringVar(&tasksDir, "tasks", filepath.Join("evals", "tasks"), "directory with task YAML files")
	cmd.Flags().StringVar(&only, "only", "", "comma-separated task ids, clouds (aws, azure, gcp) or kinds")
	cmd.Flags().StringVarP(&model, "model", "m", "", "model as provider/model (default: model from the configuration)")
	cmd.Flags().StringVar(&effort, "effort", "", "reasoning effort")
	cmd.Flags().StringSliceVar(&variants, "variant", []string{"full", "bare"}, "variants: full, bare, or another coding agent from --agents")
	cmd.Flags().StringVar(&agentsFile, "agents", filepath.Join("evals", "agents.yaml"), "file with other coding agents to run as variants")
	cmd.Flags().IntVar(&runs, "runs", 1, "runs per task and variant")
	cmd.Flags().IntVar(&parallel, "parallel", 3, "runs at the same time")
	cmd.Flags().IntVar(&maxTurns, "max-turns", 80, "model requests per run")
	cmd.Flags().DurationVar(&timeout, "timeout", 20*time.Minute, "time limit per run")
	cmd.Flags().StringVar(&out, "out", "", "results directory (default evals/results/<time>)")
	cmd.Flags().StringVar(&deploy, "deploy", "", "also deploy AWS results in this local sandbox engine and destroy them (floci, aws-emulator, moto, localstack); needs Docker")
	cmd.Flags().Lookup("deploy").NoOptDefVal = "floci"
	cmd.AddCommand(newRescoreCmd())
	cmd.AddCommand(&cobra.Command{
		Use:   "report <round dir>",
		Short: "Write report.md of a round again from its results (no checks, no model calls)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rs, name, err := eval.LoadRound(args[0])
			if err != nil {
				return err
			}
			model := ""
			if len(rs) > 0 {
				model = rs[0].Model
			}
			md := eval.Markdown(rs, model, time.Now())
			out := "report.md"
			if name != "results.jsonl" {
				out = "report." + strings.TrimSuffix(strings.TrimPrefix(name, "results."), ".jsonl") + ".md"
			}
			if err := os.WriteFile(filepath.Join(args[0], out), []byte(md), 0o644); err != nil {
				return err
			}
			fmt.Print(md)
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "compare <round dir> <round dir>",
		Short: "Compare two evaluation rounds: pass rates, and tool calls, requests and time on shared tasks",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, fa, err := eval.LoadRound(args[0])
			if err != nil {
				return err
			}
			b, fb, err := eval.LoadRound(args[1])
			if err != nil {
				return err
			}
			fmt.Printf("Comparing %s (%s) with %s (%s).\n\n", filepath.Base(args[0]), fa, filepath.Base(args[1]), fb)
			fmt.Print(eval.Compare(filepath.Base(args[0]), a, filepath.Base(args[1]), b))
			return nil
		},
	})
	return cmd
}

func newRescoreCmd() *cobra.Command {
	var tasksDir, only, deploy string
	cmd := &cobra.Command{
		Use:   "rescore <results dir>",
		Short: "Check the workspaces of an earlier run again with the current checks (no model calls)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			tasks, err := eval.LoadTasks(tasksDir)
			if err != nil {
				return err
			}
			results, err := eval.ReadJSONL(filepath.Join(args[0], "results.jsonl"))
			if err != nil {
				return err
			}
			if prev, err := eval.ReadJSONL(filepath.Join(args[0], "results.rescored.jsonl")); err == nil && len(prev) == len(results) {
				results = prev // rescore on top of the last rescore
			}
			if only != "" {
				keep := map[string]bool{}
				for _, id := range strings.Split(only, ",") {
					keep[strings.TrimSpace(id)] = true
				}
				var sel []eval.Task
				for _, t := range tasks {
					if keep[t.ID] {
						sel = append(sel, t)
					}
				}
				tasks = sel
			}
			rescored := eval.Rescore(cmd.Context(), results, tasks, deploy)
			path := filepath.Join(args[0], "results.rescored.jsonl")
			_ = os.Remove(path)
			if err := eval.WriteJSONL(path, rescored); err != nil {
				return err
			}
			model := ""
			if len(rescored) > 0 {
				model = rescored[0].Model
			}
			report := eval.Markdown(rescored, model+" (rescored)", time.Now())
			if err := os.WriteFile(filepath.Join(args[0], "report.rescored.md"), []byte(report), 0o644); err != nil {
				return err
			}
			fmt.Println(report)
			return nil
		},
	}
	cmd.Flags().StringVar(&tasksDir, "tasks", filepath.Join("evals", "tasks"), "directory with task YAML files")
	cmd.Flags().StringVar(&only, "only", "", "comma-separated task ids to check again (the others keep their last result)")
	cmd.Flags().StringVar(&deploy, "deploy", "", "also deploy AWS results in this local sandbox engine and destroy them (floci, aws-emulator, moto, localstack); needs Docker")
	cmd.Flags().Lookup("deploy").NoOptDefVal = "floci"
	return cmd
}

// externalAgents loads the agents file when a variant is neither full nor
// bare, and refuses variants it does not define.
func externalAgents(variants []string, path string) (map[string]eval.External, error) {
	var agents map[string]eval.External
	for _, v := range variants {
		if v == "full" || v == "bare" {
			continue
		}
		if agents == nil {
			var err error
			if agents, err = eval.LoadAgents(path); err != nil {
				return nil, err
			}
		}
		if _, ok := agents[v]; !ok {
			names := make([]string, 0, len(agents))
			for n := range agents {
				names = append(names, n)
			}
			sort.Strings(names)
			return nil, fmt.Errorf("unknown variant %q: use full, bare or an agent from %s (%s)", v, path, strings.Join(names, ", "))
		}
	}
	return agents, nil
}
