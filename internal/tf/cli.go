package tf

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SomnaiseResearch/terra/internal/project"
	"github.com/SomnaiseResearch/terra/internal/runner"
)

// Validate the proposal without writing staged files into the working tree.
// Reuse this root's initialized providers. This runs third-party plugin code.
func Validate(ctx context.Context, p *project.Project) (string, error) {
	return validate(ctx, p, false)
}

// ValidateFresh resolves dependencies only in the temporary proposal directory.
// The caller must obtain explicit permission for downloads and plugin execution.
func ValidateFresh(ctx context.Context, p *project.Project) (string, error) {
	return validate(ctx, p, true)
}
func validate(ctx context.Context, p *project.Project, fresh bool) (string, error) {
	dir, err := os.MkdirTemp("", "terra-check-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	if err := Snapshot(p, dir); err != nil {
		return "", err
	}
	env := terraformEnv(p)
	if fresh {
		env = []string{"TF_INPUT=0", "CHECKPOINT_DISABLE=1"}
		flags := []string{"init", "-backend=false", "-input=false", "-no-color"}
		if _, err := os.Stat(filepath.Join(dir, ".terraform.lock.hcl")); err == nil {
			flags = append(flags, "-lockfile=readonly")
		}
		if _, err := runner.Run(ctx, dir, env, 1<<20, "terraform", flags...); err != nil {
			return "", fmt.Errorf("temporary terraform init failed, check provider constraints, modules and lock file: %w", err)
		}
	}
	if b, err := runner.Run(ctx, dir, env, 65536, "terraform", "fmt", "-check", "-recursive", "-no-color"); err != nil {
		return "", fmt.Errorf("terraform fmt -check: %w %s", err, b)
	}
	b, runErr := runner.Run(ctx, dir, env, 4<<20, "terraform", "validate", "-json", "-no-color")
	var result struct {
		Format      string `json:"format_version"`
		Valid       *bool
		Diagnostics []struct {
			Severity, Summary, Detail string
			Range                     *struct {
				Filename string
				Start    struct{ Line int }
			}
		}
	}
	if err := json.Unmarshal(b, &result); err != nil || result.Valid == nil || !strings.HasPrefix(result.Format, "1.") {
		if runErr != nil {
			return "", fmt.Errorf("terraform validate failed before emitting JSON: %w", runErr)
		}
		return "", errors.New("invalid or unsupported Terraform validation response")
	}
	var report strings.Builder
	for _, d := range result.Diagnostics {
		if d.Range != nil {
			fmt.Fprintf(&report, "%s:%d ", d.Range.Filename, d.Range.Start.Line)
		}
		fmt.Fprintf(&report, "%s: %s. %s\n", d.Severity, d.Summary, d.Detail)
	}
	if !*result.Valid || runErr != nil {
		return "", fmt.Errorf("terraform validate failed\n%s", Redact(report.String()))
	}
	return "Terraform fmt and root validation passed.\n" + Redact(report.String()), nil
}

type schemaBlock struct {
	Attributes map[string]struct {
		Type                                                json.RawMessage
		Required, Optional, Computed, Sensitive, Deprecated bool
		WriteOnly                                           bool         `json:"write_only"`
		Nested                                              *schemaBlock `json:"nested_type"`
	}
	Blocks map[string]struct {
		Nesting string `json:"nesting_mode"`
		Min     int    `json:"min_items"`
		Max     int    `json:"max_items"`
		Block   schemaBlock
	} `json:"block_types"`
}

func (b schemaBlock) render(sb *strings.Builder, prefix string) {
	for _, key := range slices.Sorted(maps.Keys(b.Attributes)) {
		a := b.Attributes[key]
		mode := "read-only"
		if a.Required {
			mode = "required"
		} else if a.Optional {
			mode = "optional"
		}
		if a.Computed {
			mode += " computed"
		}
		if a.Sensitive {
			mode += " sensitive"
		}
		if a.WriteOnly {
			mode += " write-only"
		}
		if a.Deprecated {
			mode += " deprecated"
		}
		fmt.Fprintf(sb, "%s%s %s %s\n", prefix, key, a.Type, mode)
		if a.Nested != nil {
			a.Nested.render(sb, prefix+key+".")
		}
	}
	for _, key := range slices.Sorted(maps.Keys(b.Blocks)) {
		sub := b.Blocks[key]
		fmt.Fprintf(sb, "%s%s block %s min=%d", prefix, key, sub.Nesting, sub.Min)
		if sub.Max > 0 {
			fmt.Fprintf(sb, " max=%d", sub.Max)
		}
		sb.WriteByte('\n')
		sub.Block.render(sb, prefix+key+".")
	}
}

func Schema(ctx context.Context, p *project.Project, provider, kind, name string) (string, error) {
	block, version, err := loadBlock(ctx, p, provider, kind, name)
	if err != nil {
		return "", err
	}
	if version == "" {
		version = "unknown"
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s @ %s · %s %s\n", provider, version, kind, name)
	block.render(&sb, "")
	return sb.String(), nil
}
func loadBlock(ctx context.Context, p *project.Project, provider, kind, name string) (*schemaBlock, string, error) {
	if kind != "data" && kind != "resource" {
		return nil, "", errors.New("kind must be data or resource")
	}
	locks, err := Locks(p)
	if err != nil {
		return nil, "", err
	}
	raw, err := runner.Run(ctx, p.Root.Name(), []string{"TF_INPUT=0", "CHECKPOINT_DISABLE=1"}, 192<<20, "terraform", "providers", "schema", "-json")
	if err != nil {
		return nil, "", fmt.Errorf("schema unavailable, check initialization in a trusted root: %w", err)
	}
	return selectSchema(raw, provider, kind, name, locks[provider])
}
func selectSchema(raw []byte, provider, kind, name, version string) (*schemaBlock, string, error) {
	var catalog struct {
		Format    string                                `json:"format_version"`
		Providers map[string]map[string]json.RawMessage `json:"provider_schemas"`
	}
	if json.Unmarshal(raw, &catalog) != nil || !strings.HasPrefix(catalog.Format, "1.") {
		return nil, "", errors.New("invalid provider schema format")
	}
	key := "resource_schemas"
	if kind == "data" {
		key = "data_source_schemas"
	}
	id := provider
	if strings.Count(provider, "/") == 1 {
		id = "registry.terraform.io/" + provider
	}
	var entries map[string]json.RawMessage
	if json.Unmarshal(catalog.Providers[id][key], &entries) != nil {
		return nil, "", fmt.Errorf("provider %s or schema kind missing", id)
	}
	var item struct{ Block *schemaBlock }
	if json.Unmarshal(entries[name], &item) != nil || item.Block == nil {
		return nil, "", fmt.Errorf("unknown %s %s for %s", kind, name, id)
	}
	return item.Block, version, nil
}

// Snapshot copies native configuration and the dependency lock into a private directory.
func Snapshot(p *project.Project, dir string) error {
	return SnapshotForScan(p, dir, true)
}

// SnapshotForScan can omit test definitions for scanners that treat test
// directories without resource declarations as invalid Terraform roots.
func SnapshotForScan(p *project.Project, dir string, includeTests bool) error {
	paths, err := p.Files(true)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return errors.New("no native Terraform files to validate")
	}
	rootFiles, total := 0, 0
	for _, path := range paths {
		if !includeTests && strings.HasSuffix(path, ".tftest.hcl") {
			continue
		}
		if filepath.Dir(path) == "." && strings.HasSuffix(path, ".tf") {
			rootFiles++
		}
		data, err := p.Read(path)
		if err != nil {
			return err
		}
		total += len(data)
		if total > 24<<20 {
			return errors.New("configuration exceeds 24 MiB")
		}
		dest := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			return err
		}
		if err := os.WriteFile(dest, data, 0600); err != nil {
			return err
		}
	}
	if rootFiles == 0 {
		return errors.New("no root .tf file, use -C to select a module")
	}
	if _, err := Locks(p); err != nil {
		return err
	}
	const lock = ".terraform.lock.hcl"
	if data, err := p.Root.ReadFile(lock); err == nil {
		if err := os.WriteFile(filepath.Join(dir, lock), data, 0600); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
func terraformEnv(p *project.Project) []string {
	return []string{"TF_DATA_DIR=" + filepath.Join(p.Root.Name(), ".terraform"), "TF_INPUT=0", "CHECKPOINT_DISABLE=1"}
}
