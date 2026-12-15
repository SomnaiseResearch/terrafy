package sandbox

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// Destroy destroys what an Apply with Keep left in its copy.
func Destroy(ctx context.Context, r *terraform.Runner, inst *Instance, moduleDir string) error {
	return destroy(ctx, r, moduleDir, inst.Env(), ApplyOptions{}, func(string) {})
}

// StateFile returns the state file an Apply wrote in moduleDir.
func StateFile(moduleDir string) string {
	if p := filepath.Join(moduleDir, "terrafy-sandbox.tfstate"); fileExists(p) {
		return p
	}
	return filepath.Join(moduleDir, "terraform.tfstate")
}

// PlanJSON plans moduleDir (a throwaway copy) against the local state file
// in it without refreshing, so the plan compares the configuration with
// the recorded state only, the way a reviewer reads a plan. The emulator
// answers data sources. It returns terraform show -json of the plan.
func PlanJSON(ctx context.Context, r *terraform.Runner, inst *Instance, moduleDir string) ([]byte, error) {
	return planJSON(ctx, r, inst, moduleDir, "-refresh=false")
}

// DriftJSON runs a refresh-only plan of moduleDir (a copy with a local
// state) against the emulator: what changed outside Terraform.
func DriftJSON(ctx context.Context, r *terraform.Runner, inst *Instance, moduleDir string) ([]byte, error) {
	return planJSON(ctx, r, inst, moduleDir, "-refresh-only")
}

// ImportPlanJSON plans moduleDir (a copy without state) against the
// emulator with refreshing, so its import blocks read the objects they
// adopt: a clean import shows imports and nothing else.
func ImportPlanJSON(ctx context.Context, r *terraform.Runner, inst *Instance, moduleDir string) ([]byte, error) {
	return planJSON(ctx, r, inst, moduleDir, "-refresh=true")
}

// Reapply applies a copy that an Apply with Keep left again, for example
// to recreate its objects after the emulator restarted.
func Reapply(ctx context.Context, r *terraform.Runner, inst *Instance, copyDir string) error {
	out, err := runClean(ctx, r, copyDir, inst.Env(), nil, "apply", "-auto-approve", "-input=false", "-no-color", "-lock=false")
	if err != nil || out.ExitCode != 0 {
		return fmt.Errorf("apply: %v\n%s", errOr(err, out), tail(outText(out), 1500))
	}
	return nil
}

func planJSON(ctx context.Context, r *terraform.Runner, inst *Instance, moduleDir, mode string) ([]byte, error) {
	m, err := terraform.ScanModule(moduleDir)
	if err != nil {
		return nil, err
	}
	if err := overrides(moduleDir, m, inst); err != nil {
		return nil, err
	}
	if m.Backend != "" {
		// The override switches to a local backend with this path.
		src := filepath.Join(moduleDir, "terraform.tfstate")
		if data, err := os.ReadFile(src); err == nil {
			if err := os.WriteFile(filepath.Join(moduleDir, "terrafy-sandbox.tfstate"), data, 0o644); err != nil {
				return nil, err
			}
		}
	}
	env := inst.Env()
	out, err := runClean(ctx, r, moduleDir, env, nil, "init", "-input=false", "-no-color")
	if err != nil || out.ExitCode != 0 {
		return nil, fmt.Errorf("init: %v", errOr(err, out))
	}
	out, err = runClean(ctx, r, moduleDir, env, nil, "plan", mode, "-lock=false", "-input=false", "-no-color", "-out=terrafy-check.tfplan")
	if err != nil || out.ExitCode != 0 {
		return nil, fmt.Errorf("plan: %v\n%s", errOr(err, out), tail(outText(out), 2000))
	}
	out, err = runClean(ctx, r, moduleDir, env, nil, "show", "-json", "terrafy-check.tfplan")
	if err != nil || out.ExitCode != 0 {
		return nil, fmt.Errorf("show: %v", errOr(err, out))
	}
	return []byte(out.Stdout), nil
}

// PlanChange is one resource change of a plan.
type PlanChange struct {
	Address         string
	PreviousAddress string
	Actions         []string
}

// Deletes reports whether the change destroys the object (also as part of
// a replacement).
func (c PlanChange) Deletes() bool {
	for _, a := range c.Actions {
		if a == "delete" {
			return true
		}
	}
	return false
}

// Replaces reports whether the change destroys and recreates the object.
func (c PlanChange) Replaces() bool {
	if !c.Deletes() {
		return false
	}
	for _, a := range c.Actions {
		if a == "create" {
			return true
		}
	}
	return false
}

// Forgets reports whether the change removes the object from the state
// without destroying it (removed blocks with destroy = false).
func (c PlanChange) Forgets() bool {
	for _, a := range c.Actions {
		if a == "forget" {
			return true
		}
	}
	return false
}

// ManagedChanges reads the managed resource changes of a plan in JSON.
func ManagedChanges(planJSON []byte) ([]PlanChange, error) {
	var p struct {
		ResourceChanges []struct {
			Address         string `json:"address"`
			PreviousAddress string `json:"previous_address"`
			Mode            string `json:"mode"`
			Change          struct {
				Actions []string `json:"actions"`
			} `json:"change"`
		} `json:"resource_changes"`
	}
	if err := json.Unmarshal(planJSON, &p); err != nil {
		return nil, err
	}
	var out []PlanChange
	for _, rc := range p.ResourceChanges {
		if rc.Mode != "managed" {
			continue
		}
		out = append(out, PlanChange{Address: rc.Address, PreviousAddress: rc.PreviousAddress, Actions: rc.Change.Actions})
	}
	return out, nil
}

// StateIDs maps the id of every managed resource instance in a state file
// to its address.
func StateIDs(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var st struct {
		Resources []struct {
			Module    string `json:"module"`
			Mode      string `json:"mode"`
			Type      string `json:"type"`
			Name      string `json:"name"`
			Instances []struct {
				IndexKey   any            `json:"index_key"`
				Attributes map[string]any `json:"attributes"`
			} `json:"instances"`
		} `json:"resources"`
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, err
	}
	ids := map[string]string{}
	for _, r := range st.Resources {
		if r.Mode != "managed" {
			continue
		}
		base := r.Type + "." + r.Name
		if r.Module != "" {
			base = r.Module + "." + base
		}
		for _, in := range r.Instances {
			addr := base
			switch k := in.IndexKey.(type) {
			case string:
				addr += fmt.Sprintf("[%q]", k)
			case float64:
				addr += fmt.Sprintf("[%d]", int(k))
			}
			if id, ok := in.Attributes["id"].(string); ok && id != "" {
				ids[id] = addr
			}
		}
	}
	return ids, nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// GenerateConfig plans moduleDir (a copy with import blocks) against the
// emulator with -generate-config-out and returns the configuration
// Terraform wrote for the imported objects.
func GenerateConfig(ctx context.Context, r *terraform.Runner, inst *Instance, moduleDir string) ([]byte, error) {
	m, err := terraform.ScanModule(moduleDir)
	if err != nil {
		return nil, err
	}
	if err := overrides(moduleDir, m, inst); err != nil {
		return nil, err
	}
	env := inst.Env()
	out, err := runClean(ctx, r, moduleDir, env, nil, "init", "-input=false", "-no-color")
	if err != nil || out.ExitCode != 0 {
		return nil, fmt.Errorf("init: %v", errOr(err, out))
	}
	gen := filepath.Join(moduleDir, "generated.tf")
	_ = os.Remove(gen)
	out, err = runClean(ctx, r, moduleDir, env, nil, "plan", "-input=false", "-no-color", "-lock=false", "-generate-config-out=generated.tf")
	data, rerr := os.ReadFile(gen)
	if rerr != nil {
		return nil, fmt.Errorf("plan wrote no configuration: %v\n%s", errOr(err, out), tail(outText(out), 2000))
	}
	if err != nil || out.ExitCode != 0 {
		// Terraform writes what it could generate even when the plan fails
		// afterwards (the generated code usually needs fixing first).
		return data, fmt.Errorf("plan after generating: %v\n%s", errOr(err, out), tail(outText(out), 3000))
	}
	return data, nil
}
