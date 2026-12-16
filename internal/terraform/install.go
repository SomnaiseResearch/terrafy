package terraform

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	hcversion "github.com/hashicorp/go-version"
	"github.com/hashicorp/hc-install/product"
	"github.com/hashicorp/hc-install/releases"
)

// Requirement is what a project says about the Terraform version it needs.
type Requirement struct {
	// Pinned is an exact version from a .terraform-version file (the
	// convention of tfenv and tenv), and PinnedFrom that file.
	Pinned, PinnedFrom string
	// Constraints are the required_version settings of the project's
	// modules.
	Constraints []VersionConstraint
}

// VersionConstraint is one module's required_version.
type VersionConstraint struct{ Module, Constraint string }

// Empty reports whether the project names no version.
func (r Requirement) Empty() bool { return r.Pinned == "" && len(r.Constraints) == 0 }

// ProjectRequirement reads the .terraform-version file of the project
// root or a directory above it (up to the home directory) and the
// required_version of every module in the workspace.
func ProjectRequirement(ws *Workspace) Requirement {
	var r Requirement
	home, _ := os.UserHomeDir()
	for dir := ws.Root; ; dir = filepath.Dir(dir) {
		p := filepath.Join(dir, ".terraform-version")
		if data, err := os.ReadFile(p); err == nil {
			text := strings.TrimSpace(strings.SplitN(string(data), "\n", 2)[0])
			text = strings.TrimPrefix(text, "v")
			if v, err := hcversion.NewVersion(text); err == nil && v.Original() != "" {
				r.Pinned, r.PinnedFrom = v.String(), p
			} else if _, err := hcversion.NewConstraint(text); err == nil {
				// tenv accepts a constraint there too.
				r.Constraints = append(r.Constraints, VersionConstraint{Module: p, Constraint: text})
			}
			break
		}
		if dir == home || filepath.Dir(dir) == dir {
			break
		}
	}
	for _, m := range ws.Modules {
		if m.RequiredVersion != "" {
			rel := m.Rel
			if rel == "" {
				rel = "."
			}
			r.Constraints = append(r.Constraints, VersionConstraint{Module: rel, Constraint: m.RequiredVersion})
		}
	}
	return r
}

// Allows reports whether a Terraform version meets the requirement, and
// otherwise what it fails.
func (r Requirement) Allows(v string) (bool, string) {
	ver, err := hcversion.NewVersion(v)
	if err != nil {
		return false, "unknown version " + v
	}
	if r.Pinned != "" && ver.String() != r.Pinned {
		return false, fmt.Sprintf("%s pins %s", r.PinnedFrom, r.Pinned)
	}
	for _, c := range r.Constraints {
		cs, err := hcversion.NewConstraint(c.Constraint)
		if err != nil {
			continue
		}
		if !cs.Check(ver) {
			return false, fmt.Sprintf("required_version %q in %s", c.Constraint, c.Module)
		}
	}
	return true, ""
}

func (r Requirement) constraints() (hcversion.Constraints, error) {
	var all hcversion.Constraints
	for _, c := range r.Constraints {
		cs, err := hcversion.NewConstraint(c.Constraint)
		if err != nil {
			return nil, fmt.Errorf("required_version %q in %s: %v", c.Constraint, c.Module, err)
		}
		all = append(all, cs...)
	}
	return all, nil
}

// EnsureTerraform returns a Terraform binary that meets the requirement:
// have when it does; else the newest version in cacheDir that does; else
// the release the requirement names (the pinned version, or the newest
// that meets every constraint), downloaded from releases.hashicorp.com
// into cacheDir with its checksum and HashiCorp's signature verified.
// OpenTofu is kept as it is. note says what changed, for the user.
func EnsureTerraform(ctx context.Context, have *Binary, req Requirement, cacheDir string) (*Binary, string, error) {
	if have != nil && have.IsTofu() {
		return have, "", nil
	}
	why := "no terraform binary was found"
	if have != nil {
		ok, failed := req.Allows(have.Version)
		if ok || have.Version == "unknown" {
			return have, "", nil
		}
		why = fmt.Sprintf("%s does not allow the installed %s", failed, have.Version)
	}
	cs, err := req.constraints()
	if err != nil {
		return have, "", err
	}
	if b := cachedTerraform(ctx, cacheDir, req); b != nil {
		return b, fmt.Sprintf("Using Terraform %s for this project (from %s): %s.", b.Version, cacheDir, why), nil
	}
	installMu.Lock()
	defer installMu.Unlock()
	// Another session may have installed it meanwhile.
	if b := cachedTerraform(ctx, cacheDir, req); b != nil {
		return b, fmt.Sprintf("Using Terraform %s for this project (from %s): %s.", b.Version, cacheDir, why), nil
	}
	if req.Pinned == "" && len(cs) == 0 {
		return have, "", fmt.Errorf("%s, and the project names no version to install", why)
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return have, "", err
	}
	tmp, err := os.MkdirTemp(cacheDir, ".install-")
	if err != nil {
		return have, "", err
	}
	defer os.RemoveAll(tmp)
	ictx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	var path string
	if req.Pinned != "" {
		v := hcversion.Must(hcversion.NewVersion(req.Pinned))
		path, err = (&releases.ExactVersion{Product: product.Terraform, Version: v, InstallDir: tmp, Timeout: 3 * time.Minute}).Install(ictx)
	} else {
		path, err = (&releases.LatestVersion{Product: product.Terraform, Constraints: cs, InstallDir: tmp, Timeout: 3 * time.Minute}).Install(ictx)
	}
	if err == nil {
		// Move it to its version's directory, where the cache finds it; a
		// directory that is there already is kept.
		if b := binaryAt(ctx, path); b != nil {
			dst := filepath.Join(cacheDir, b.Version)
			if _, serr := os.Stat(dst); serr != nil {
				if rerr := os.Rename(tmp, dst); rerr == nil {
					path = filepath.Join(dst, filepath.Base(path))
				}
			} else {
				path = filepath.Join(dst, filepath.Base(path))
			}
		}
	}
	if err != nil {
		return have, "", fmt.Errorf("%s, and installing a matching Terraform failed: %v", why, err)
	}
	b := binaryAt(ctx, path)
	if b == nil {
		return have, "", fmt.Errorf("the installed Terraform at %s does not run", path)
	}
	return b, fmt.Sprintf("Installed Terraform %s for this project from releases.hashicorp.com (checksum and signature verified): %s.", b.Version, why), nil
}

// installMu serializes installs of one process: parallel sessions (an
// evaluation) would download the same release at once.
var installMu sync.Mutex

// cachedTerraform returns the newest Terraform in cacheDir that meets the
// requirement.
func cachedTerraform(ctx context.Context, cacheDir string, req Requirement) *Binary {
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return nil
	}
	var versions []*hcversion.Version
	for _, e := range entries {
		if v, err := hcversion.NewVersion(e.Name()); err == nil && e.IsDir() {
			if ok, _ := req.Allows(v.String()); ok {
				versions = append(versions, v)
			}
		}
	}
	sort.Sort(sort.Reverse(hcversion.Collection(versions)))
	for _, v := range versions {
		if b := binaryAt(ctx, filepath.Join(cacheDir, v.Original(), "terraform")); b != nil && b.Version == v.String() {
			return b
		}
	}
	return nil
}

func binaryAt(ctx context.Context, path string) *Binary {
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		return nil
	}
	v := version(ctx, path)
	if v == "unknown" {
		return nil
	}
	return &Binary{Path: path, Name: "terraform", Version: v}
}

// ResolveBinary finds the Terraform binary for a project. A binary named
// in the configuration is used as it is. Otherwise the installed
// terraform (or tofu) is used when it meets the project's
// .terraform-version and required_version settings; when it does not,
// or none is installed, and install is not "off", a matching Terraform
// comes from the cache or is downloaded (see EnsureTerraform). note tells
// the user what happened; err is a warning when a binary is returned.
func ResolveBinary(ctx context.Context, preferred, install, root, cacheDir string) (*Binary, string, error) {
	bin, derr := Detect(ctx, preferred)
	if preferred != "" || install == "off" {
		return bin, "", derr
	}
	ws, err := Scan(root)
	if err != nil {
		return bin, "", derr
	}
	req := ProjectRequirement(ws)
	if req.Empty() {
		if bin != nil {
			return bin, "", nil
		}
		req.Constraints = []VersionConstraint{{Module: "no Terraform installed", Constraint: ">= 1.0"}}
	}
	b, note, err := EnsureTerraform(ctx, bin, req, cacheDir)
	if b == nil {
		if err == nil {
			err = derr
		}
		return nil, "", err
	}
	return b, note, err
}
