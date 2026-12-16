// Package cost estimates what a plan costs with Infracost, when it is
// installed and configured. Terrafy never estimates costs with the model.
package cost

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Estimate is the monthly cost of a plan.
type Estimate struct {
	Currency string
	// Past is the monthly cost before the plan, Total after it, Diff the
	// change. A nil value means Infracost could not price it.
	Past, Total, Diff *float64
	// Changes are the resources whose monthly cost changes, largest change
	// first.
	Changes []ResourceCost
}

// ResourceCost is the monthly cost change of one resource.
type ResourceCost struct {
	Address string
	Monthly float64
}

// Available reports whether Infracost can run: the binary is installed and
// an API key is configured (INFRACOST_API_KEY or its credentials file).
func Available() bool {
	if _, err := exec.LookPath("infracost"); err != nil {
		return false
	}
	if os.Getenv("INFRACOST_API_KEY") != "" {
		return true
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(home, ".config", "infracost", "credentials.yml"))
	return err == nil
}

type infracostJSON struct {
	Currency             string  `json:"currency"`
	TotalMonthlyCost     *string `json:"totalMonthlyCost"`
	PastTotalMonthlyCost *string `json:"pastTotalMonthlyCost"`
	DiffTotalMonthlyCost *string `json:"diffTotalMonthlyCost"`
	Projects             []struct {
		Diff *struct {
			Resources []struct {
				Name        string  `json:"name"`
				MonthlyCost *string `json:"monthlyCost"`
			} `json:"resources"`
		} `json:"diff"`
	} `json:"projects"`
}

// FromPlan prices a plan in JSON (terraform show -json) with infracost
// breakdown. Infracost sends resource types and attributes, not the plan
// file, to its pricing API.
func FromPlan(ctx context.Context, planJSON string) (*Estimate, error) {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, "infracost", "breakdown", "--path", planJSON, "--format", "json", "--log-level", "warn")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("infracost: %s", firstLine(msg))
	}
	return parse(out)
}

func parse(data []byte) (*Estimate, error) {
	var j infracostJSON
	if err := json.Unmarshal(data, &j); err != nil {
		return nil, fmt.Errorf("infracost output: %w", err)
	}
	e := &Estimate{Currency: j.Currency, Past: num(j.PastTotalMonthlyCost), Total: num(j.TotalMonthlyCost), Diff: num(j.DiffTotalMonthlyCost)}
	if e.Currency == "" {
		e.Currency = "USD"
	}
	for _, p := range j.Projects {
		if p.Diff == nil {
			continue
		}
		for _, r := range p.Diff.Resources {
			if v := num(r.MonthlyCost); v != nil && math.Abs(*v) >= 0.005 {
				e.Changes = append(e.Changes, ResourceCost{Address: r.Name, Monthly: *v})
			}
		}
	}
	sort.SliceStable(e.Changes, func(i, k int) bool { return math.Abs(e.Changes[i].Monthly) > math.Abs(e.Changes[k].Monthly) })
	return e, nil
}

func num(s *string) *float64 {
	if s == nil || *s == "" {
		return nil
	}
	v, err := strconv.ParseFloat(*s, 64)
	if err != nil {
		return nil
	}
	return &v
}

// Summary is one line for plan results, such as
// "Cost: +12.40 USD per month (88.00 to 100.40), estimated by Infracost".
func (e *Estimate) Summary() string {
	if e == nil || e.Diff == nil {
		return "Cost: Infracost could not price this plan."
	}
	line := fmt.Sprintf("Cost: %s %s per month", signed(*e.Diff), e.Currency)
	if e.Past != nil && e.Total != nil {
		line += fmt.Sprintf(" (%.2f to %.2f)", *e.Past, *e.Total)
	}
	line += ", estimated by Infracost (usage-based prices assume zero usage unless an infracost-usage.yml says otherwise)"
	if len(e.Changes) > 0 {
		var parts []string
		for i, c := range e.Changes {
			if i == 5 {
				parts = append(parts, fmt.Sprintf("and %d more", len(e.Changes)-5))
				break
			}
			parts = append(parts, fmt.Sprintf("%s %s", c.Address, signed(c.Monthly)))
		}
		line += ". Largest changes: " + strings.Join(parts, ", ")
	}
	return line
}

func signed(v float64) string {
	if v >= 0 {
		return fmt.Sprintf("+%.2f", v)
	}
	return fmt.Sprintf("%.2f", v)
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// FromDir prices a Terraform directory from its code, as when everything
// in it is new: Infracost reads the HCL and its variable files.
func FromDir(ctx context.Context, dir string) (*Estimate, error) {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, "infracost", "breakdown", "--path", dir, "--format", "json", "--log-level", "warn")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("infracost: %s", firstLine(msg))
	}
	e, err := parse(out)
	if err != nil {
		return nil, err
	}
	if e.Total != nil && (e.Diff == nil || e.Past == nil || *e.Past == 0) {
		zero := 0.0
		e.Past, e.Diff = &zero, e.Total
	}
	return e, nil
}

// Over says how an estimate breaks the limits: the monthly increase and
// the monthly total; zero limits are not checked. Nothing is over when
// Infracost could not price it.
func (e *Estimate) Over(maxIncrease, maxTotal float64) []string {
	if e == nil {
		return nil
	}
	var out []string
	if maxIncrease > 0 && e.Diff != nil && *e.Diff > maxIncrease {
		out = append(out, fmt.Sprintf("it raises the monthly cost by %.2f %s, more than the %.2f %s one change may add", *e.Diff, e.Currency, maxIncrease, e.Currency))
	}
	if maxTotal > 0 && e.Total != nil && *e.Total > maxTotal {
		out = append(out, fmt.Sprintf("the module would cost %.2f %s per month, more than the limit of %.2f %s", *e.Total, e.Currency, maxTotal, e.Currency))
	}
	return out
}

// Compare is the change from one estimate of a module to another, with
// the resources whose monthly cost changes.
func Compare(base, head *Estimate) *Estimate {
	e := &Estimate{Currency: head.Currency, Past: base.Total, Total: head.Total}
	if base.Total != nil && head.Total != nil {
		d := *head.Total - *base.Total
		e.Diff = &d
	}
	per := map[string]float64{}
	for _, c := range head.Changes {
		per[c.Address] += c.Monthly
	}
	for _, c := range base.Changes {
		per[c.Address] -= c.Monthly
	}
	for addr, v := range per {
		if math.Abs(v) >= 0.005 {
			e.Changes = append(e.Changes, ResourceCost{Address: addr, Monthly: v})
		}
	}
	sort.SliceStable(e.Changes, func(i, k int) bool {
		if math.Abs(e.Changes[i].Monthly) != math.Abs(e.Changes[k].Monthly) {
			return math.Abs(e.Changes[i].Monthly) > math.Abs(e.Changes[k].Monthly)
		}
		return e.Changes[i].Address < e.Changes[k].Address
	})
	return e
}
