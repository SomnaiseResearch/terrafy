package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/SomnaiseResearch/terrafy/internal/cost"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/pelletier/go-toml/v2"
	"github.com/spf13/cobra"

	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"github.com/SomnaiseResearch/terrafy/internal/buildinfo"
	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/guard"
	"github.com/SomnaiseResearch/terrafy/internal/llm/providers"
	"github.com/SomnaiseResearch/terrafy/internal/session"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/ui"
)

func newVersionCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			info := buildinfo.Get()
			if asJSON {
				data, _ := json.MarshalIndent(info, "", "  ")
				fmt.Println(string(data))
				return nil
			}
			fmt.Println(brand.Binary, info.String())
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return cmd
}

type check struct {
	name, state, detail string
	ok                  int // 1 ok, 0 missing optional, -1 problem
}

func newDoctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check models, Terraform, scanners, sandbox and cloud tooling",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			t := ui.Current()
			lipgloss.Println(ui.Logo(terminalWidth()))
			fmt.Println()
			cwd, _ := os.Getwd()
			loaded, err := config.Load(config.Options{Cwd: cwd})
			if err != nil {
				return err
			}
			cfg := loaded.Config
			var sections []struct {
				title  string
				checks []check
			}
			add := func(title string, checks []check) {
				sections = append(sections, struct {
					title  string
					checks []check
				}{title, checks})
			}

			// Configuration.
			var cc []check
			for _, l := range loaded.Layers {
				state, ok := "not present", 0
				if l.Loaded {
					state, ok = "loaded", 1
				}
				detail := l.Path
				if len(l.Dropped) > 0 {
					detail += "  (ignored until trusted: " + strings.Join(l.Dropped, ", ") + ")"
					ok = -1
				}
				cc = append(cc, check{l.Name + " config", state, detail, ok})
			}
			trusted := config.IsTrusted(loaded.HomeDir, loaded.ProjectRoot)
			cc = append(cc, check{"project", map[bool]string{true: "trusted", false: "not trusted"}[trusted], loaded.ProjectRoot, map[bool]int{true: 1, false: 0}[trusted]})
			add("Configuration", cc)

			// Models.
			var mc []check
			if cfg.Model != "" {
				mc = append(mc, check{"model", cfg.Model, "", 1})
			} else {
				mc = append(mc, check{"model", "not chosen", "there is no default: the interface asks on first start, and terrafy models lists what your keys and local servers offer", 0})
			}
			for _, av := range providers.Detect(cfg) {
				ok := 0
				state := "no credentials"
				if av.Ready {
					ok, state = 1, "ready"
				}
				if strings.Contains(av.Reason, "local server") {
					state = "local"
				}
				mc = append(mc, check{av.ID, state, av.Reason, ok})
			}
			add("Models", mc)

			// Terraform.
			var tc []check
			bin, berr := terraform.Detect(ctx, cfg.Terraform.Binary)
			if berr == nil {
				tc = append(tc, check{bin.Name, bin.Version, bin.Path, 1})
			} else {
				tc = append(tc, check{"terraform", "missing", "Terrafy installs the version the project needs, or install Terraform or OpenTofu", 0})
			}
			// What the project asks for, and whether the binary fits.
			if ws, err := terraform.Scan(loaded.ProjectRoot); err == nil {
				if req := terraform.ProjectRequirement(ws); !req.Empty() {
					var asks []string
					if req.Pinned != "" {
						asks = append(asks, req.Pinned+" (.terraform-version)")
					}
					for _, c := range req.Constraints {
						asks = append(asks, c.Constraint+" ("+c.Module+")")
					}
					switch ok, why := req.Allows(versionOf(bin)); {
					case ok:
						tc = append(tc, check{"project version", "fits", strings.Join(asks, ", "), 1})
					case cfg.Terraform.Install == "off":
						tc = append(tc, check{"project version", "does not fit", why + "; terraform.install is off", -1})
					default:
						tc = append(tc, check{"project version", "installed on use", why + "; Terrafy fetches a matching release into " + filepath.Join(loaded.HomeDir, "cache", "terraform"), 0})
					}
				}
			}
			for _, name := range []string{"tofu", "terragrunt", "terraform-ls", "terraform-docs"} {
				tc = append(tc, binaryCheck(ctx, name, "--version"))
			}
			add("Terraform", tc)
			if berr == nil {
				var fc []check
				for _, f := range bin.Features() {
					if f.Available {
						fc = append(fc, check{f.Name, "available", "", 1})
					} else {
						fc = append(fc, check{f.Name, "unavailable", "needs " + f.Need, 0})
					}
				}
				add("Features of "+bin.Display(), fc)
			}

			// Security and lint.
			var sc []check
			for _, name := range []string{"tflint", "trivy", "checkov", "tfsec", "conftest", "infracost"} {
				c := binaryCheck(ctx, name, "--version")
				if name == "infracost" && c.ok == 1 && !cost.Available() {
					c.ok = -1
					c.detail = "no API key: set INFRACOST_API_KEY or run infracost auth login, else plans show no costs"
				}
				sc = append(sc, c)
			}
			for _, name := range []string{"kics", "terrascan", "opa"} {
				sc = append(sc, binaryCheck(ctx, name, "version"))
			}
			add("Security, lint and cost", sc)

			// Shell sandbox: the second line behind the static checks.
			switch {
			case cfg.Permissions.ShellSandbox == "off":
				add("Shell sandbox", []check{{"shell sandbox", "off", "[permissions] shell_sandbox = \"off\": only the static checks guard state files and keys in shell commands", 0}})
			case tools.NewShellSandbox(cfg.Permissions.ProtectedPaths) != nil:
				add("Shell sandbox", []check{{"shell sandbox", "on", "sandbox-exec: shell commands cannot read state files or private keys", 1}})
			default:
				add("Shell sandbox", []check{{"shell sandbox", "not available", "this platform has no sandbox-exec: only the static checks guard state files and keys in shell commands", 0}})
			}

			// Terraform guard: every terraform a shell command starts.
			switch {
			case cfg.Permissions.TerraformGuard == "off":
				add("Terraform guard", []check{{"terraform guard", "off", "[permissions] terraform_guard = \"off\": a script that runs terraform apply is not stopped", 0}})
			case guard.Supported():
				add("Terraform guard", []check{{"terraform guard", "on", "terraform, tofu and terragrunt started by shell commands and their scripts are checked before they run", 1}})
			default:
				add("Terraform guard", []check{{"terraform guard", "not available", "Windows: only the static checks see terraform in shell commands", 0}})
			}

			// Web search: services with a key first, then the free ones.
			search := tools.WebSearchTool{Backend: cfg.Web.Search, SearxURL: cfg.Web.SearxURL, Keys: cfg.StoredKeys, NoFree: !cfg.Web.FreeOn()}
			order := search.Backends()
			switch {
			case len(order) == 0:
				add("Web search", []check{{"web search", "off", "the free services are off and no key or SearXNG URL is set; /settings (Web) changes it", 0}})
			case order[0] == "parallel" || order[0] == "exa-free" || order[0] == "keenable":
				add("Web search", []check{{"web search", "free services", "no key needed: Parallel, Exa and Keenable in turn (free tiers, rate limited), DuckDuckGo last; a Brave, Tavily or Exa key in /settings (Web) raises the limits", 1}})
			case order[0] == "duckduckgo":
				add("Web search", []check{{"web search", "duckduckgo", "DuckDuckGo limits automated queries; [web] search = \"auto\" also uses the free services", 0}})
			default:
				add("Web search", []check{{"web search", strings.Join(order, " → "), "", 1}})
			}

			// Sandbox and cloud.
			var oc []check
			oc = append(oc, binaryCheck(ctx, "docker", "--version"))
			oc = append(oc, binaryCheck(ctx, "aws-emulator", "--version"))
			for _, name := range []string{"aws", "az", "gcloud"} {
				oc = append(oc, binaryCheck(ctx, name, "--version"))
			}
			add("Sandbox and cloud", oc)

			for _, s := range sections {
				lipgloss.Println(t.Title.Render(s.title))
				for _, c := range s.checks {
					mark := t.Fg(t.Success).Render("✓")
					switch c.ok {
					case 0:
						mark = t.Faint.Render("·")
					case -1:
						mark = t.Fg(t.Warning).Render("!")
					}
					line := fmt.Sprintf("  %s %-18s %s", mark, c.name, c.state)
					if c.detail != "" {
						line += "  " + t.Faint.Render(c.detail)
					}
					lipgloss.Println(line)
				}
				fmt.Println()
			}
			return nil
		},
	}
}

func binaryCheck(ctx context.Context, name, versionFlag string) check {
	path, err := exec.LookPath(name)
	if err != nil {
		return check{name, "not installed", "", 0}
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, path, versionFlag)
	cmd.Env = append(os.Environ(), "CHECKPOINT_DISABLE=1", "NO_COLOR=1")
	out, _ := cmd.CombinedOutput()
	v := firstVersion(string(out))
	if v == "" {
		v = "installed"
	}
	return check{name, v, path, 1}
}

var versionRE = regexp.MustCompile(`\d+\.\d+(?:\.\d+)?`)

func firstVersion(s string) string { return versionRE.FindString(s) }

func newSessionsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "sessions",
		Short: "List the sessions of this project",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, _ := os.Getwd()
			root := config.ProjectRoot(cwd)
			list, err := session.List(config.HomeDir(), root)
			if err != nil {
				return err
			}
			t := ui.Current()
			if len(list) == 0 {
				fmt.Println("No sessions in this project yet.")
				return nil
			}
			for _, s := range list {
				lipgloss.Println(fmt.Sprintf("%s  %s  %s", t.Code.Render(s.ID), t.Faint.Render(s.Updated.Local().Format("2006-01-02 15:04")), s.Title))
			}
			fmt.Println()
			lipgloss.Println(t.Faint.Render("Resume with: " + brand.Binary + " --resume <id>   or the latest with: " + brand.Binary + " -c"))
			return nil
		},
	}
}

func newConfigCmd() *cobra.Command {
	// Runnable, so that an unknown subcommand is an error, not help.
	cmd := &cobra.Command{Use: "config", Short: "Show or create configuration", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error { return cmd.Help() }}
	cmd.AddCommand(&cobra.Command{
		Use:   "show",
		Short: "Print the merged configuration",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, _ := os.Getwd()
			loaded, err := config.Load(config.Options{Cwd: cwd})
			if err != nil {
				return err
			}
			data, err := toml.Marshal(loaded.Config)
			if err != nil {
				return err
			}
			fmt.Print(string(data))
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "path",
		Short: "Print the configuration file locations",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, _ := os.Getwd()
			root := config.ProjectRoot(cwd)
			fmt.Println("user:   ", filepath.Join(config.HomeDir(), "config.toml"))
			fmt.Println("project:", filepath.Join(root, brand.ProjectDirName, "config.toml"))
			fmt.Println("local:  ", filepath.Join(root, brand.ProjectDirName, "config.local.toml"))
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "trust",
		Short: "Trust this project's configuration (hooks, MCP servers, allow rules)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, _ := os.Getwd()
			root := config.ProjectRoot(cwd)
			if err := config.SetTrusted(config.HomeDir(), root, true); err != nil {
				return err
			}
			fmt.Println("Trusted", root)
			return nil
		},
	})
	return cmd
}

// versionOf is a binary's version, or none.
func versionOf(b *terraform.Binary) string {
	if b == nil {
		return "none"
	}
	return b.Version
}
