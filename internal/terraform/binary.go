// Package terraform drives the Terraform or OpenTofu CLI and understands its
// configuration language, plans, schemas and registry documentation.
package terraform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Binary is a detected Terraform or OpenTofu executable.
type Binary struct {
	Path    string
	Name    string // "terraform" or "tofu"
	Version string
}

// IsTofu reports whether the binary is OpenTofu.
func (b *Binary) IsTofu() bool { return b != nil && b.Name == "tofu" }

// Display returns e.g. "terraform 1.13.1".
func (b *Binary) Display() string {
	if b == nil {
		return "not found"
	}
	return b.Name + " " + b.Version
}

// ErrNotFound is returned when neither terraform nor tofu is installed.
var ErrNotFound = errors.New("neither terraform nor tofu was found on PATH")

// Detect finds the binary. preferred may be "terraform", "tofu" or a path.
func Detect(ctx context.Context, preferred string) (*Binary, error) {
	candidates := []string{"terraform", "tofu"}
	if preferred != "" {
		candidates = []string{preferred}
	}
	for _, c := range candidates {
		path, err := exec.LookPath(c)
		if err != nil {
			continue
		}
		b := &Binary{Path: path, Name: filepath.Base(c)}
		if strings.Contains(b.Name, "tofu") {
			b.Name = "tofu"
		} else {
			b.Name = "terraform"
		}
		b.Version = version(ctx, path)
		return b, nil
	}
	if preferred != "" {
		return nil, fmt.Errorf("terraform binary %q not found", preferred)
	}
	return nil, ErrNotFound
}

func version(ctx context.Context, path string) string {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, path, "version", "-json")
	cmd.Env = append(cmd.Environ(), "CHECKPOINT_DISABLE=1")
	out, err := cmd.Output()
	if err != nil {
		return "unknown"
	}
	var v struct {
		TerraformVersion string `json:"terraform_version"`
	}
	if json.Unmarshal(out, &v) == nil && v.TerraformVersion != "" {
		return v.TerraformVersion
	}
	return "unknown"
}

// Feature is something Terrafy offers that needs a minimum Terraform.
type Feature struct {
	Name      string
	Available bool
	// Need says what it needs when it is not available.
	Need string
}

// Features lists the Terrafy features that depend on the Terraform version
// and whether this binary has what they need.
func (b *Binary) Features() []Feature {
	terraformAtLeast := func(v string) bool { return b != nil && !b.IsTofu() && meets(b.Version, ">= "+v) }
	return []Feature{
		{"virtual plans (terrafy diff, tf_diff, reviews)", terraformAtLeast("1.11.0"), "Terraform 1.11 or later"},
		{"write-only arguments (password_wo)", terraformAtLeast("1.11.0"), "Terraform 1.11 or later (Terrafy has not checked OpenTofu)"},
		{"imports by resource identity (terrafy split)", terraformAtLeast("1.12.0"), "Terraform 1.12 or later; imports by ID work before"},
		{"removed blocks (terrafy split)", b != nil && meets(b.Version, ">= 1.7.0"), "Terraform 1.7 or later"},
	}
}
