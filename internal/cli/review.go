package cli

import (
	"context"
	"errors"
	"fmt"
	"github.com/SomnaiseResearch/terrafy/internal/graph"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/app"
	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"github.com/SomnaiseResearch/terrafy/internal/llm"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tftools"
)

func init() { extraCommands = append(extraCommands, newReviewCmd) }

// reviewStage is one gate stage of one module.
type reviewStage struct{ name, status, detail string }

func newReviewCmd() *cobra.Command {
	var base, pr, model string
	var post, ai, failOnDestroy bool
	var virtualPlans int
	cmd := &cobra.Command{
		Use:   "review",
		Short: "Check the Terraform modules a branch changes and write a pull request summary (no model needed)",
		Long: "Finds the modules with .tf files changed since --base, runs the quality gate on them (schema, validate,\n" +
			"offline plan, structure, policies and scanners) and prints a Markdown summary. For every root module the\n" +
			"branch changes (directly or through a module it calls) it adds a virtual plan: what the branch does to each\n" +
			"object, without credentials or state (Terraform 1.11 or later). It names the root modules that read a changed\n" +
			"module's state through terraform_remote_state or tfe_outputs, and blocks when the branch removes an output\n" +
			"they read. With --post it is added to the pull request as a comment through the gh CLI.\n\n" +
			"Exit code 0: nothing blocks. Suggestions and existing objects the branch would destroy or replace are\n" +
			"warnings; --fail-on-destroy makes those destroys block too. 2: something blocks: a gate finding that must\n" +
			"be fixed, a caller in the repository that would fail, a removed output another root module reads, or with\n" +
			"--fail-on-destroy a destroy or replacement of an existing object. 1: an error, such as an unknown --base or\n" +
			"a failed --post.",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			files, related, mergeBase, top, err := changedTerraformFiles(ctx, base)
			if err != nil {
				return err
			}
			// The top level, not the working directory: the review is the
			// same from every directory of the repository.
			e, env, err := engineFor(ctx, top)
			if err != nil {
				return err
			}
			byDir := map[string][]string{}
			// deleted holds the files of modules the branch removed
			// entirely, by module directory.
			deleted := map[string][]string{}
			for _, abs := range files {
				if _, err := os.Stat(abs); err != nil {
					dir := filepath.Dir(abs)
					if _, derr := os.Stat(dir); derr != nil {
						deleted[dir] = append(deleted[dir], abs)
						continue
					}
					// A deleted file: check what remains of its module, so
					// the destroy check sees the objects it declared.
					if _, ok := byDir[dir]; !ok {
						byDir[dir] = nil
					}
					continue
				}
				byDir[filepath.Dir(abs)] = append(byDir[filepath.Dir(abs)], abs)
			}
			// Variable files, lock files and tests change what a module
			// does too: their module is checked as a whole.
			for _, abs := range related {
				dir := filepath.Dir(abs)
				if strings.HasSuffix(abs, ".tftest.hcl") && filepath.Base(dir) == "tests" {
					dir = filepath.Dir(dir)
				}
				if _, ok := byDir[dir]; ok {
					continue
				}
				if m, err := terraform.ScanModule(dir); err == nil && len(m.Files) > 0 {
					byDir[dir] = nil
				}
			}
			dirs := make([]string, 0, len(byDir)+len(deleted))
			for d := range byDir {
				dirs = append(dirs, d)
			}
			for d := range deleted {
				dirs = append(dirs, d)
			}
			sort.Strings(dirs)

			var b strings.Builder
			fmt.Fprintf(&b, "## %s review\n\n", brand.Name)
			if len(dirs) == 0 {
				b.WriteString("No Terraform files changed.\n")
			}
			// destroying is true when the branch would destroy or replace an
			// existing object; it blocks only with --fail-on-destroy.
			blocking, destroying := false, false
			g := &tftools.Gate{E: e, Env: env, BaseRef: mergeBase, Review: true}
			for _, dir := range dirs {
				if gone, ok := deleted[dir]; ok {
					if writeDeletedModule(ctx, &b, env.Rel(dir), top, mergeBase, gone, failOnDestroy) {
						destroying = true
					}
					continue
				}
				var stages []reviewStage
				text, ok := g.CheckModule(ctx, dir, byDir[dir], func(ev agent.Event) {
					if ev.Kind == agent.EvGate && ev.GateStatus != "running" && ev.GateStage != "done" {
						for i := range stages {
							if stages[i].name == ev.GateStage {
								stages[i] = reviewStage{ev.GateStage, ev.GateStatus, ev.Text} // the last status wins
								return
							}
						}
						stages = append(stages, reviewStage{ev.GateStage, ev.GateStatus, ev.Text})
					}
				})
				// The interface against the merge base, and the modules in
				// the repository that call this one.
				contract, broken := contractSection(ctx, e.Workspace(), top, mergeBase, dir)
				if broken {
					ok = false
				}
				var must, notes, destroys []string
				for _, line := range strings.Split(text, "\n") {
					line = strings.TrimSpace(line)
					switch {
					case strings.HasPrefix(line, "MUST FIX: "):
						must = append(must, strings.TrimPrefix(line, "MUST FIX: "))
					case strings.HasPrefix(line, "note: destroy: "):
						destroys = append(destroys, strings.TrimPrefix(line, "note: destroy: "))
					case strings.HasPrefix(line, "note: "):
						notes = append(notes, strings.TrimPrefix(line, "note: "))
					}
				}
				if len(destroys) > 0 {
					destroying = true
					if failOnDestroy {
						ok = false
					}
				}
				if !ok {
					blocking = true
				}
				rel := env.Rel(dir)
				mark := "✅"
				if !ok {
					mark = "❌"
				}
				fmt.Fprintf(&b, "### %s `%s`\n\n", mark, rel)
				var chips []string
				for _, s := range stages {
					icon := map[string]string{"pass": "✅", "fail": "❌", "skip": "➖", "note": "💡"}[s.status]
					chips = append(chips, icon+" "+s.name)
				}
				if len(chips) > 0 {
					b.WriteString(strings.Join(chips, " · ") + "\n\n")
				}
				b.WriteString(contract)
				if len(destroys) > 0 {
					b.WriteString("**⚠️ Would destroy existing objects** (check that this is intended)\n\n")
					for _, d := range destroys {
						b.WriteString("- " + d + "\n")
					}
					b.WriteString("\n")
				}
				if len(must) > 0 {
					b.WriteString("**Must fix**\n\n")
					for _, m := range must {
						b.WriteString("- " + m + "\n")
					}
					b.WriteString("\n")
				}
				if len(notes) > 0 {
					fmt.Fprintf(&b, "<details><summary>%d suggestion(s)</summary>\n\n", len(notes))
					for _, n := range notes {
						b.WriteString("- " + n + "\n")
					}
					b.WriteString("\n</details>\n\n")
				}
				// A picture of the module, for modules small enough to read.
				if g, err := graph.Build(dir); err == nil && len(g.Nodes) > 1 && len(g.Nodes) <= 60 {
					fmt.Fprintf(&b, "<details><summary>Resource graph (%d objects)</summary>\n\n```mermaid\n%s```\n\n</details>\n\n", len(g.Nodes), graph.Mermaid(g))
				}
			}
			roots, rootsBroken, rootsDestroy := rootSections(ctx, e, env, top, mergeBase, affectedRoots(e.Workspace(), dirs, deleted), virtualPlans, cmd.ErrOrStderr())
			b.WriteString(roots)
			if rootsBroken {
				blocking = true
			}
			if rootsDestroy {
				destroying = true
			}
			if destroying && failOnDestroy {
				blocking = true
				b.WriteString("**❌ The branch would destroy or replace existing objects, and `--fail-on-destroy` blocks that.**\n\n")
			}
			if ai && len(dirs) > 0 {
				summary, err := aiReview(ctx, base, model, b.String())
				if err != nil {
					fmt.Fprintf(os.Stderr, "AI review skipped: %v\n", err)
				} else if summary != "" {
					b.WriteString("### Reviewer notes\n\n" + summary + "\n\n")
				}
			}
			fmt.Fprintf(&b, "<sub>%s checks: provider schema, terraform validate, offline plan with mocked providers, structure, built-in policies and installed scanners. Virtual plans apply the base version with mocked providers and plan the branch against it: no credentials and no state; for AWS the real provider, offline, names the updates it would replace.</sub>\n", brand.Name)
			report := b.String()
			fmt.Fprint(cmd.OutOrStdout(), report)
			if post {
				if err := postComment(ctx, pr, report); err != nil {
					return err
				}
			}
			if blocking {
				return exitError{code: 2}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&base, "base", "origin/main", "compare against this ref (merge base)")
	cmd.Flags().BoolVar(&post, "post", false, "post the summary to the pull request with gh")
	cmd.Flags().StringVar(&pr, "pr", "", "pull request number for --post (default: the current branch's)")
	cmd.Flags().BoolVar(&ai, "ai", false, "add reviewer notes written by the model (read-only; costs model tokens)")
	cmd.Flags().StringVarP(&model, "model", "m", "", "model for --ai as provider/model")
	cmd.Flags().IntVar(&virtualPlans, "virtual-plans", 3, "plan at most this many changed root modules virtually (0 turns virtual plans off)")
	cmd.Flags().BoolVar(&failOnDestroy, "fail-on-destroy", false, "exit with code 2 when the branch would destroy or replace existing objects (by default a warning)")
	return cmd
}

// changedTerraformFiles lists the .tf files changed between the merge base
// of base and the working tree as absolute paths, and returns the merge
// base and the top level of the repository. git names the files relative
// to the top level, whichever directory review runs in.
func changedTerraformFiles(ctx context.Context, base string) (files, related []string, mergeBase, top string, err error) {
	git := func(args ...string) (string, error) {
		out, err := exec.CommandContext(ctx, "git", args...).Output()
		return strings.TrimSpace(string(out)), err
	}
	if _, err := exec.LookPath("git"); err != nil {
		return nil, nil, "", "", errors.New("terrafy review needs git, which is not installed")
	}
	if top, err = git("rev-parse", "--show-toplevel"); err != nil {
		return nil, nil, "", "", errors.New("terrafy review compares a branch with --base, so it runs in a git repository, and this directory is not in one")
	}
	top = filepath.Clean(top)
	if _, err := git("-C", top, "rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
		return nil, nil, "", "", errors.New("the repository has no commits yet, so there is no branch to compare with --base")
	}
	if _, err := git("-C", top, "rev-parse", "--verify", "--quiet", base+"^{commit}"); err != nil {
		return nil, nil, "", "", unknownBase(ctx, top, base)
	}
	if mergeBase, err = git("-C", top, "merge-base", base, "HEAD"); err != nil {
		return nil, nil, "", "", fmt.Errorf("--base %s and HEAD have no commit in common", base)
	}
	out, err := git("-C", top, "diff", "--name-only", mergeBase)
	if err != nil {
		return nil, nil, "", "", fmt.Errorf("git diff %s: %w", mergeBase, err)
	}
	for _, f := range strings.Split(out, "\n") {
		abs := filepath.Join(top, filepath.FromSlash(f))
		switch {
		case strings.HasSuffix(f, ".tf"):
			files = append(files, abs)
		case strings.HasSuffix(f, ".tfvars"), strings.HasSuffix(f, ".tfvars.json"), strings.HasSuffix(f, ".tftest.hcl"), path.Base(f) == ".terraform.lock.hcl":
			related = append(related, abs)
		}
	}
	return files, related, mergeBase, top, nil
}

// unknownBase explains a --base that names no commit: most often the
// default origin/main in a clone without that remote or not fetched yet.
func unknownBase(ctx context.Context, top, base string) error {
	out, _ := exec.CommandContext(ctx, "git", "-C", top, "remote").Output()
	remotes := strings.Fields(string(out))
	remote, _, isRemote := strings.Cut(base, "/")
	switch {
	case isRemote && slices.Contains(remotes, remote):
		return fmt.Errorf("--base %s does not exist here: run git fetch %s, or pass another branch with --base", base, remote)
	case isRemote && len(remotes) == 0:
		return fmt.Errorf("--base %s does not exist: this repository has no remotes, so pass a local branch, for example --base main", base)
	}
	return fmt.Errorf("--base %s is not a branch, tag or commit of this repository", base)
}

// writeDeletedModule reports a module the branch deleted with all its
// files: where it is deployed, Terraform would destroy every object it
// managed. What it declared comes from the merge base. It reports whether
// the module declared objects; block marks the module as blocking.
func writeDeletedModule(ctx context.Context, b *strings.Builder, rel, top, mergeBase string, files []string, block bool) bool {
	srcs := map[string][]byte{}
	for _, f := range files {
		name, err := filepath.Rel(top, f)
		if err != nil {
			continue
		}
		if data, err := exec.CommandContext(ctx, "git", "-C", top, "show", mergeBase+":"+filepath.ToSlash(name)).Output(); err == nil {
			srcs[name] = data
		}
	}
	before := terraform.ExistingFromSources("git", srcs)
	var objects []string
	for addr := range before.Resources {
		objects = append(objects, "`"+addr+"`")
	}
	sort.Strings(objects)
	for _, name := range before.Modules {
		objects = append(objects, "`module."+name+"` and every object in it")
	}
	if len(objects) == 0 {
		fmt.Fprintf(b, "### ✅ `%s` (deleted)\n\nThis branch deletes the module. It declared no resources, so nothing is destroyed.\n\n", rel)
		return false
	}
	mark := "⚠️"
	if block {
		mark = "❌"
	}
	fmt.Fprintf(b, "### %s `%s` (deleted)\n\n", mark, rel)
	b.WriteString("**⚠️ Would destroy existing objects** (check that this is intended)\n\n")
	b.WriteString("This branch deletes the module: if it is deployed, Terraform would destroy every object it managed.\n\n")
	for _, o := range objects {
		b.WriteString("- " + o + "\n")
	}
	b.WriteString("\n")
	return true
}

// reviewMarker identifies Terrafy's review comment, so a new push updates
// it instead of adding another comment.
const reviewMarker = "<!-- terrafy-review -->"

func postComment(ctx context.Context, pr, body string) error {
	tmp, err := os.CreateTemp("", "terrafy-review-*.md")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(reviewMarker + "\n" + body); err != nil {
		return err
	}
	tmp.Close()
	gh := func(args ...string) (string, error) {
		out, err := exec.CommandContext(ctx, "gh", args...).Output()
		return strings.TrimSpace(string(out)), err
	}
	if pr == "" {
		if n, err := gh("pr", "view", "--json", "number", "-q", ".number"); err == nil {
			pr = n
		}
	}
	// Update the earlier review comment when there is one we may edit.
	if repo, err := gh("repo", "view", "--json", "nameWithOwner", "-q", ".nameWithOwner"); err == nil && pr != "" {
		ids, err := gh("api", "--paginate", "repos/"+repo+"/issues/"+pr+"/comments",
			"-q", `.[] | select(.body | startswith("`+reviewMarker+`")) | .id`)
		if err == nil && ids != "" {
			lines := strings.Split(ids, "\n")
			id := lines[len(lines)-1]
			if _, err := gh("api", "-X", "PATCH", "repos/"+repo+"/issues/comments/"+id, "-F", "body=@"+tmp.Name()); err == nil {
				fmt.Fprintln(os.Stderr, "Updated the review comment on pull request "+pr+".")
				return nil
			}
		}
	}
	args := []string{"pr", "comment"}
	if pr != "" {
		args = append(args, pr)
	}
	args = append(args, "--body-file", tmp.Name())
	c := exec.CommandContext(ctx, "gh", args...)
	c.Stdout, c.Stderr = os.Stderr, os.Stderr
	return c.Run()
}

const aiReviewPrompt = `Review the Terraform changes of this branch as a strict senior infrastructure engineer. You are in read-only plan mode: read the diff and the files, do not change anything.

Run: git diff %s -- '*.tf' to see the changes. The quality gate already ran; its results:

%s

Write 3 to 8 short bullets for the pull request: risks the gate cannot see (destroys or replacements, renames without moved blocks, blast radius, missing variables or outputs, naming and structure, cost), and whether the change does what its files suggest. Name files and resource addresses. Do not repeat the gate's findings unless you add something. End with one line: "Verdict: ready", "Verdict: ready after fixes" or "Verdict: needs rework".`

// aiReview asks the model for reviewer notes in read-only plan mode.
func aiReview(ctx context.Context, base, model, gateReport string) (string, error) {
	mb, err := exec.CommandContext(ctx, "git", "merge-base", base, "HEAD").Output()
	if err != nil {
		return "", err
	}
	f := &rootFlags{model: model, mode: "plan"}
	a, err := app.New(ctx, appOptions(f, false), func(agent.Event) {})
	if err != nil {
		return "", err
	}
	defer a.Close()
	if err := a.Agent.Run(ctx, fmt.Sprintf(aiReviewPrompt, strings.TrimSpace(string(mb)), gateReport)); err != nil {
		return "", err
	}
	h := a.Agent.History()
	for i := len(h) - 1; i >= 0; i-- {
		if h[i].Role == llm.RoleAssistant {
			if t := strings.TrimSpace(h[i].Text()); t != "" {
				return t, nil
			}
		}
	}
	return "", nil
}

// contractSection compares the interface of a changed module (variables,
// outputs, moved blocks) with the merge base, and checks the modules in the
// repository that call it. broken is true when a caller would fail.
func contractSection(ctx context.Context, ws *terraform.Workspace, top, mergeBase, dir string) (section string, broken bool) {
	rel, err := filepath.Rel(top, dir)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", false
	}
	prefix := ""
	if rel != "." {
		prefix = filepath.ToSlash(rel) + "/"
	}
	listing, err := exec.CommandContext(ctx, "git", "-C", top, "ls-tree", "--name-only", mergeBase, "--", prefix).Output()
	if err != nil {
		return "", false
	}
	tmp, err := os.MkdirTemp("", "terrafy-contract-")
	if err != nil {
		return "", false
	}
	defer os.RemoveAll(tmp)
	n := 0
	for _, p := range strings.Split(strings.TrimSpace(string(listing)), "\n") {
		if !strings.HasSuffix(p, ".tf") {
			continue
		}
		data, err := exec.CommandContext(ctx, "git", "-C", top, "show", mergeBase+":"+p).Output()
		if err != nil || os.WriteFile(filepath.Join(tmp, filepath.Base(p)), data, 0o644) != nil {
			continue
		}
		n++
	}
	if n == 0 {
		return "", false // a new module has no earlier interface
	}
	before, err := terraform.ScanModule(tmp)
	if err != nil {
		return "", false
	}
	after, err := terraform.ScanModule(dir)
	if err != nil {
		return "", false
	}
	changes := terraform.CompareContract(before, after)
	callers := ws.CallersOf(dir)
	var problems []string
	for _, c := range callers {
		problems = append(problems, terraform.CallerProblems(c, before, after)...)
	}
	if len(changes) == 0 && len(problems) == 0 {
		return "", false
	}
	var b strings.Builder
	b.WriteString("**Module interface**\n\n")
	for _, p := range problems {
		b.WriteString("- ❌ " + p + "\n")
	}
	breaking := false
	for _, c := range changes {
		icon := "⚠️"
		if c.Breaking {
			icon, breaking = "💥", true
		}
		b.WriteString("- " + icon + " " + c.Message + "\n")
	}
	if breaking && len(callers) == 0 {
		b.WriteString("\nNo module in this repository calls it. If it is published, the breaking changes need a new major version.\n")
	}
	return b.String() + "\n", len(problems) > 0
}
