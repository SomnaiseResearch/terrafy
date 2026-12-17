package tftools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/cost"
)

// costAvailable is cost.Available; tests replace it.
var costAvailable = cost.Available

// priced is a change Infracost priced, or why it could not.
type priced struct {
	est *cost.Estimate
	err error
}

// budgetFindings prices the turn's change with Infracost when it is
// installed and holds it against the team's cost limits: a change over a
// limit blocks, any other cost change is a note the agent passes on.
// Infracost reads the module's code twice, as the turn found it and as it
// is now; a module new in this turn is priced whole, and without a turn
// snapshot only its total is known. status and detail are for the gate's
// cost stage.
func (g *Gate) budgetFindings(ctx context.Context, dir string) (found []gateFinding, status, detail string) {
	c := g.E.Cfg.Cost
	if c.Infracost == "off" || !costAvailable() {
		return nil, "", ""
	}
	rel, err := filepath.Rel(g.E.Root, dir)
	if err != nil || strings.HasPrefix(rel, "..") {
		return nil, "", ""
	}
	headKey, ok := projectHash(g.E.Root)
	if !ok {
		return nil, "", ""
	}
	head := g.price("head:"+headKey+":"+rel, func() (*cost.Estimate, error) { return cost.FromDir(ctx, dir) })
	if head.err != nil {
		return []gateFinding{{blocking: false, text: "cost: Infracost could not price the change (" + oneLine(head.err.Error(), 160) + ")"}}, "skip", "Infracost failed"
	}
	est := head.est
	tree, snapshot := g.turnTree()
	switch {
	case !snapshot:
		// Only the total is known.
		total := *est
		total.Past, total.Diff, total.Changes = nil, nil, nil
		est = &total
	case moduleInTree(tree, dir):
		base := g.price("base:"+treeHash(tree)+":"+rel, func() (*cost.Estimate, error) {
			baseRoot, err := os.MkdirTemp("", "terrafy-cost-base-")
			if err != nil {
				return nil, err
			}
			defer os.RemoveAll(baseRoot)
			if err := copyProject(g.E.Root, baseRoot); err != nil {
				return nil, err
			}
			if err := restoreTree(baseRoot, g.E.Root, tree); err != nil {
				return nil, err
			}
			return cost.FromDir(ctx, filepath.Join(baseRoot, rel))
		})
		if base.err != nil {
			return []gateFinding{{blocking: false, text: "cost: Infracost could not price the module as the turn found it (" + oneLine(base.err.Error(), 160) + ")"}}, "skip", "Infracost failed"
		}
		est = cost.Compare(base.est, head.est)
	}
	if est == nil || est.Total == nil {
		return nil, "skip", "not priced"
	}
	over := est.Over(c.MaxMonthlyIncrease, c.MaxMonthlyTotal)
	if est.Diff == nil {
		line := fmt.Sprintf("the module costs %.2f %s per month, estimated by Infracost", *est.Total, est.Currency)
		if len(over) > 0 {
			return []gateFinding{{blocking: true, text: "cost: " + strings.Join(over, "; ") + " (" + line + "). Make it cheaper, or ask the user whether to raise [cost] max_monthly_total in their own configuration."}}, "fail", fmt.Sprintf("%.2f %s/month", *est.Total, est.Currency)
		}
		return nil, "pass", fmt.Sprintf("%.2f %s/month", *est.Total, est.Currency)
	}
	change := fmt.Sprintf("%+.2f %s/month", *est.Diff, est.Currency)
	if len(over) > 0 {
		return []gateFinding{{blocking: true, text: "cost: " + strings.Join(over, "; ") + ". " + est.Summary() + ". Make the change cheaper (a smaller " +
			"class or size, fewer instances, lifecycle rules for storage), or ask the user whether to raise [cost] max_monthly_increase " +
			"or max_monthly_total in their own configuration."}}, "fail", change
	}
	if math.Abs(*est.Diff) < 0.005 {
		return nil, "pass", "no cost change"
	}
	return []gateFinding{{blocking: false, relay: true, text: "cost: " + est.Summary() + ". Tell the user what the change costs per month."}}, "pass", change
}

// turnTree is the turn's snapshot of the Terraform files.
func (g *Gate) turnTree() (map[string][]byte, bool) {
	if g.Review || g.Env == nil || g.Env.Checkpoints == nil {
		return nil, false
	}
	return g.Env.Checkpoints.Tree()
}

// moduleInTree says whether a module had Terraform files when the turn
// began.
func moduleInTree(tree map[string][]byte, dir string) bool {
	for path := range tree {
		if filepath.Dir(path) == filepath.Clean(dir) && strings.HasSuffix(path, ".tf") {
			return true
		}
	}
	return false
}

// treeHash hashes a snapshot of files.
func treeHash(tree map[string][]byte) string {
	paths := make([]string, 0, len(tree))
	for p := range tree {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	h := sha256.New()
	for _, p := range paths {
		fmt.Fprintf(h, "%s\x00%d\x00", p, len(tree[p]))
		h.Write(tree[p])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// price runs a pricing once per key in the session.
func (g *Gate) price(key string, run func() (*cost.Estimate, error)) priced {
	g.mu.Lock()
	if p, ok := g.prices[key]; ok {
		g.mu.Unlock()
		return p
	}
	g.mu.Unlock()
	est, err := run()
	p := priced{est, err}
	g.mu.Lock()
	if g.prices == nil {
		g.prices = map[string]priced{}
	}
	g.prices[key] = p
	g.mu.Unlock()
	return p
}

// BudgetLines state the team's cost limits for the system prompt.
func BudgetLines(c config.Cost) []string {
	var parts []string
	if c.MaxMonthlyIncrease > 0 {
		parts = append(parts, fmt.Sprintf("one change may raise a module's monthly cost by at most %.2f", c.MaxMonthlyIncrease))
	}
	if c.MaxMonthlyTotal > 0 {
		parts = append(parts, fmt.Sprintf("a module may cost at most %.2f per month", c.MaxMonthlyTotal))
	}
	if len(parts) == 0 {
		return nil
	}
	line := "Budget: " + strings.Join(parts, ", and ") + " (in the currency Infracost reports, USD unless configured)."
	if c.Infracost == "off" || !costAvailable() {
		line += " Infracost is not available here, so nothing checks it: choose sizes with the budget in mind and say what the change will cost."
	} else {
		line += " The quality gate prices every change and blocks one over the limits; tf_apply refuses a plan over them."
	}
	return []string{line}
}
