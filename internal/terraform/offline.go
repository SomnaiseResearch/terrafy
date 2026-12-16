package terraform

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2/hclsyntax"
)

// offlineHelpers are providers that need no cloud and plan anywhere.
var offlineHelpers = []string{"hashicorp/random", "hashicorp/null", "hashicorp/local", "hashicorp/tls", "hashicorp/time", "hashicorp/archive"}

// offlineEnv gives the AWS provider dummy credentials and an endpoint that
// refuses connections: nothing reaches a cloud, and real credentials of the
// environment are not used.
var offlineEnv = []string{
	"AWS_ACCESS_KEY_ID=terrafy-offline",
	"AWS_SECRET_ACCESS_KEY=terrafy-offline",
	"AWS_SESSION_TOKEN=",
	"AWS_PROFILE=",
	"AWS_DEFAULT_PROFILE=",
	"AWS_REGION=us-east-1",
	"AWS_DEFAULT_REGION=us-east-1",
	"AWS_ENDPOINT_URL=http://127.0.0.1:9",
	"AWS_EC2_METADATA_DISABLED=true",
	"AWS_CONFIG_FILE=" + os.DevNull,
	"AWS_SHARED_CREDENTIALS_FILE=" + os.DevNull,
}

const offlineProvider = `  skip_credentials_validation = true
  skip_requesting_account_id  = true
  skip_metadata_api_check     = true
  skip_region_validation      = true
`

// localRemoteStates names the module's terraform_remote_state data
// sources whose backend is the literal "local".
func localRemoteStates(m *Module) map[string]bool {
	out := map[string]bool{}
	eachBlock(m, func(b *hclsyntax.Block, _ []byte) {
		if b.Type == "data" && len(b.Labels) == 2 && b.Labels[0] == "terraform_remote_state" && literalString(b.Body.Attributes["backend"]) == "local" {
			out[b.Labels[1]] = true
		}
	})
	return out
}

// LocalState returns the module's local state file, if there is one.
func LocalState(moduleDir string) (string, bool) {
	p := filepath.Join(moduleDir, "terraform.tfstate")
	if info, err := os.Stat(p); err == nil && info.Size() > 0 {
		return p, true
	}
	return "", false
}

// OfflineStatePlan plans a copy of the project against the module's local
// state file, without credentials and without refreshing. It compares the
// configuration with the recorded state, which shows moves, updates,
// replacements and destroys, but not changes made outside Terraform. AWS
// providers get dummy credentials and an endpoint that refuses connections,
// so nothing reaches a cloud; data sources that need the API make it fail.
func (r *Runner) OfflineStatePlan(ctx context.Context, projectRoot, moduleDir, outDir string, m *Module, o PlanOptions) (*PlanResult, error) {
	state, ok := LocalState(moduleDir)
	if !ok {
		return nil, fmt.Errorf("no local terraform.tfstate")
	}
	if m.Backend != "" && m.Backend != "local" {
		return nil, fmt.Errorf("the module uses the %s backend: its state is not local", m.Backend)
	}
	var other []string
	localStates := localRemoteStates(m)
	for _, b := range append(append([]Block{}, m.Resources...), m.DataSources...) {
		_, src := m.ProviderFor(b.Type, b.Provider)
		// Of the built-in provider, terraform_data needs nothing, and
		// terraform_remote_state only reading a local file: another
		// backend would be read with whatever credentials the machine has.
		helper := src == "hashicorp/aws" || (IsBuiltinProvider(src) && (b.Type != "terraform_remote_state" || localStates[b.Name]))
		for _, h := range offlineHelpers {
			if strings.HasPrefix(src, h) {
				helper = true
			}
		}
		if !helper {
			other = append(other, src)
		}
	}
	if len(other) > 0 {
		sort.Strings(other)
		return nil, fmt.Errorf("offline plans support AWS only, this module uses %s", strings.Join(other, ", "))
	}
	work, err := os.MkdirTemp("", "terrafy-offline-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	if err := copyConfig(projectRoot, work); err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(projectRoot, moduleDir)
	if err != nil || strings.HasPrefix(rel, "..") {
		return nil, fmt.Errorf("the module is outside the project")
	}
	dir := filepath.Join(work, rel)
	data, err := os.ReadFile(state)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "terraform.tfstate"), data, 0o600); err != nil {
		return nil, err
	}
	var override strings.Builder
	override.WriteString("# Written by Terrafy for an offline plan. Never applied.\n")
	hasDefault := false
	for _, p := range m.ProviderConfigs {
		switch {
		case p == "aws":
			hasDefault = true
			override.WriteString("provider \"aws\" {\n" + offlineProvider + "}\n")
		case strings.HasPrefix(p, "aws."):
			fmt.Fprintf(&override, "provider \"aws\" {\n  alias = %q\n%s}\n", strings.TrimPrefix(p, "aws."), offlineProvider)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "zz_terrafy_offline_override.tf"), []byte(override.String()), 0o644); err != nil {
		return nil, err
	}
	if !hasDefault {
		extra := "# Written by Terrafy for an offline plan.\nprovider \"aws\" {\n" + offlineProvider + "}\n"
		if err := os.WriteFile(filepath.Join(dir, "zz_terrafy_offline_provider.tf"), []byte(extra), 0o644); err != nil {
			return nil, err
		}
	}
	if out, err := r.InitScratch(ctx, dir, nil); err != nil || out.ExitCode != 0 {
		msg := "init failed"
		if out != nil {
			msg += ": " + firstErrorLine(out.Combined())
		}
		return nil, fmt.Errorf("%s", msg)
	}
	// Called modules bring providers the check above cannot see; the lock
	// file names them all. An external data source would run its program
	// during the plan, another cloud's provider would use real credentials.
	for addr := range ReadLockFile(filepath.Join(dir, ".terraform.lock.hcl")) {
		short := strings.TrimPrefix(FullAddress(addr), "registry.terraform.io/")
		ok := short == "hashicorp/aws"
		for _, h := range offlineHelpers {
			ok = ok || short == h
		}
		if !ok {
			return nil, fmt.Errorf("offline plans support AWS only, the configuration's modules use %s", addr)
		}
	}
	no := false
	o.Refresh = &no
	o.RefreshOnly = false
	o.Env = append(append([]string{}, o.Env...), offlineEnv...)
	return r.Plan(ctx, dir, outDir, o)
}
