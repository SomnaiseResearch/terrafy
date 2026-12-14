package sandbox

import (
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/SomnaiseResearch/terra/internal/terraform"
)

// Unsupported lists the providers of a module that the AWS sandbox cannot
// serve (helpers such as random or tls run anywhere).
func Unsupported(m *terraform.Module) []string {
	providers := map[string]bool{}
	for _, b := range append(append([]terraform.Block{}, m.Resources...), m.DataSources...) {
		_, src := m.ProviderFor(b.Type, b.Provider)
		providers[src] = true
	}
	var other []string
	for p := range providers {
		if p == "hashicorp/aws" {
			continue
		}
		helper := false
		for _, h := range []string{"hashicorp/random", "hashicorp/null", "hashicorp/local", "hashicorp/tls", "hashicorp/time", "hashicorp/archive"} {
			if strings.HasPrefix(p, h) {
				helper = true
			}
		}
		if !helper {
			other = append(other, p)
		}
	}
	sort.Strings(other)
	return other
}

// MissingVariables lists variables without a default when no tfvars file
// next to the module could set them.
func MissingVariables(dir string, m *terraform.Module) []string {
	var missing []string
	for _, v := range m.Variables {
		if !v.HasDefault {
			missing = append(missing, v.Name)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		n := e.Name()
		if n == "terraform.tfvars" || n == "terraform.tfvars.json" || strings.HasSuffix(n, ".auto.tfvars") || strings.HasSuffix(n, ".auto.tfvars.json") {
			return nil // values may come from there; apply reports what is still missing
		}
	}
	sort.Strings(missing)
	return missing
}

var (
	applyErrorRE = regexp.MustCompile(`(?m)^(?:│\s*)?Error: (.+)$`)
	applyWithRE  = regexp.MustCompile(`(?m)^(?:│\s*)?\s*with ([^,\s]+),`)
)

// ApplyErrors extracts "address: message" pairs from a terraform apply log.
func ApplyErrors(log string) []string {
	var out []string
	locs := applyErrorRE.FindAllStringSubmatchIndex(log, -1)
	for i, loc := range locs {
		msg := strings.TrimSpace(log[loc[2]:loc[3]])
		end := len(log)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		if w := applyWithRE.FindStringSubmatch(log[loc[1]:end]); w != nil {
			msg = w[1] + ": " + msg
		}
		out = append(out, oneLine(msg, 300))
		if len(out) == 5 {
			break
		}
	}
	return out
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n-3] + "..."
	}
	return s
}
