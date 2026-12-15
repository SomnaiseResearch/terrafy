package sandbox

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// helperProviders run without a cloud account; anything else but AWS
// would reach a real cloud with the user's credentials.
var helperProviders = []string{"hashicorp/random", "hashicorp/null", "hashicorp/local", "hashicorp/tls", "hashicorp/time", "hashicorp/archive"}

// supported reports whether the AWS sandbox can serve a provider source
// (hashicorp/aws or registry.terraform.io/hashicorp/aws).
func supported(src string) bool {
	src = strings.ToLower(src)
	for _, prefix := range []string{"registry.terraform.io/", "registry.opentofu.org/"} {
		src = strings.TrimPrefix(src, prefix)
	}
	if src == "hashicorp/aws" {
		return true
	}
	for _, h := range helperProviders {
		if src == h {
			return true
		}
	}
	return false
}

// Unsupported lists the providers that the AWS sandbox cannot serve, in a
// module and the local modules it calls: those of its resources and data
// sources, provider blocks and required_providers. Registry and git
// modules are only known after terraform init; Apply checks the lock file
// then.
func Unsupported(m *terraform.Module) []string {
	providers := map[string]bool{}
	seen := map[string]bool{}
	var walk func(m *terraform.Module, depth int)
	walk = func(m *terraform.Module, depth int) {
		if m == nil || seen[m.Dir] || depth > 16 {
			return
		}
		seen[m.Dir] = true
		for _, b := range append(append([]terraform.Block{}, m.Resources...), m.DataSources...) {
			_, src := m.ProviderFor(b.Type, b.Provider)
			providers[src] = true
		}
		for _, cfg := range m.ProviderConfigs {
			_, src := m.ProviderFor(strings.SplitN(cfg, ".", 2)[0], "")
			providers[src] = true
		}
		for _, req := range m.RequiredProviders {
			if req.Source != "" {
				providers[req.Source] = true
			}
		}
		for _, call := range m.ModuleCalls {
			if !strings.HasPrefix(call.Source, "./") && !strings.HasPrefix(call.Source, "../") {
				continue
			}
			child, err := terraform.ScanModule(filepath.Join(m.Dir, call.Source))
			if err == nil {
				walk(child, depth+1)
			}
		}
	}
	walk(m, 0)
	var other []string
	for p := range providers {
		if !supported(p) {
			other = append(other, p)
		}
	}
	sort.Strings(other)
	return other
}

var lockProviderRE = regexp.MustCompile(`(?m)^provider\s+"([^"]+)"`)

// LockedUnsupported lists the providers in a .terraform.lock.hcl that the
// sandbox cannot serve. After terraform init the lock file names every
// provider of the configuration, registry and git modules included.
func LockedUnsupported(dir string) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(dir, ".terraform.lock.hcl"))
	if err != nil {
		return nil, err
	}
	var other []string
	for _, m := range lockProviderRE.FindAllStringSubmatch(string(data), -1) {
		if !supported(m[1]) {
			other = append(other, m[1])
		}
	}
	sort.Strings(other)
	return other, nil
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
