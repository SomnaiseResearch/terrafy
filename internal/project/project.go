// Package project holds an in-memory proposal. Only Save changes project files.
package project

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/pmezard/go-difflib/difflib"
)

const MaxFile = 512 << 10

type Change struct {
	Before, After []byte
	Exists        bool
	Mode          fs.FileMode
}

type Project struct {
	Root    *os.Root
	Pending map[string]Change
}

func Open(dir string) (*Project, error) {
	path, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	return &Project{r, make(map[string]Change)}, nil
}

func Config(name string) bool {
	return strings.HasSuffix(name, ".tf") || strings.HasSuffix(name, ".tftest.hcl")
}
func Allowed(path string) bool {
	if !fs.ValidPath(path) || path == "." || strings.IndexFunc(path, unicode.IsControl) >= 0 || strings.Contains(path, "\\") {
		return false
	}
	for _, part := range strings.Split(path, "/") {
		if strings.HasPrefix(part, ".") || part == "target" || part == "vendor" || part == "node_modules" {
			return false
		}
	}
	switch filepath.Base(path) {
	case "Makefile", "Dockerfile", "go.mod", "go.sum", "go.work", "Cargo.lock", "package.json", "tsconfig.json", "requirements.txt", "Gemfile", "pom.xml", "CMakeLists.txt":
		return true
	}
	switch filepath.Ext(path) {
	case ".c", ".h", ".cpp", ".hpp", ".cs", ".fs", ".swift", ".kt", ".scala", ".php", ".lua", ".bash", ".zsh", ".vue", ".svelte", ".mjs", ".cjs", ".graphql", ".proto", ".gradle", ".xml":
		return true
	case ".md", ".go", ".rs", ".java", ".rb", ".sql", ".tsx", ".jsx", ".css", ".html", ".rego", ".toml", ".py", ".sh", ".ts", ".js", ".tftpl", ".tpl", ".yaml", ".yml":
		return true
	}
	return Config(path)
}

func (p *Project) HasTerraformChanges() bool {
	for path := range p.Pending {
		if Config(path) || strings.HasSuffix(path, ".tftpl") {
			return true
		}
	}
	return false
}

// Check every component to avoid following an alias to excluded directories.
func (p *Project) Check(path string) error {
	if !Allowed(path) {
		return errors.New("use a project-relative source path (no hidden, state, plan, tfvars or credential files)")
	}
	return p.noLinks(path)
}

// OpenPlan is intentionally separate from source-file read access. Only the
// policy evaluator can consume a plan after explicit approval.
func (p *Project) OpenPlan(path string) (*os.File, error) {
	if !strings.HasSuffix(path, ".json") || !Allowed(path+".tf") || strings.Contains(path, ".tfvars") || strings.Contains(path, ".tfstate") {
		return nil, errors.New("use a project-relative .json plan")
	}
	if err := p.noLinks(path); err != nil {
		return nil, err
	}
	info, err := p.Root.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular plan file")
	}
	return p.Root.Open(path)
}
func (p *Project) noLinks(path string) error {
	for cur := path; cur != "."; cur = filepath.Dir(cur) {
		info, err := p.Root.Lstat(cur)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err == nil && info.Mode()&fs.ModeSymlink != 0 {
			return errors.New("symlink paths are excluded")
		}
	}
	return nil
}

func (p *Project) disk(path string) (Change, error) {
	if err := p.Check(path); err != nil {
		return Change{}, err
	}
	info, err := p.Root.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Change{Mode: 0644}, nil
	}
	if err != nil {
		return Change{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxFile {
		return Change{}, fmt.Errorf("%s is not a regular source file under 512 KiB", path)
	}
	f, err := p.Root.Open(path)
	if err != nil {
		return Change{}, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxFile+1))
	if err != nil {
		return Change{}, err
	}
	if len(b) > MaxFile || !utf8.Valid(b) || bytes.ContainsRune(b, 0) {
		return Change{}, errors.New("oversize or binary file")
	}
	return Change{b, b, true, info.Mode().Perm()}, nil
}
func (p *Project) Read(path string) ([]byte, error) {
	if c, ok := p.Pending[path]; ok {
		return c.After, nil
	}
	c, err := p.disk(path)
	if err == nil && !c.Exists {
		err = fs.ErrNotExist
	}
	return c.Before, err
}

func (p *Project) Files(configOnly bool) ([]string, error) {
	var paths []string
	err := fs.WalkDir(p.Root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && path != "." && !Allowed(path+"/main.tf") {
			return fs.SkipDir
		}
		if configOnly && strings.HasSuffix(path, ".tf.json") {
			return fmt.Errorf("%s: JSON configuration is unsupported, select a native HCL root", path)
		}
		if configOnly && Config(path) && !d.Type().IsRegular() {
			return fmt.Errorf("%s: expected a regular configuration file", path)
		}
		if !d.Type().IsRegular() || !Allowed(path) || configOnly && !Config(path) {
			return nil
		}
		if len(paths) >= 4096 {
			return errors.New("more than 4096 files, choose a smaller root with -C")
		}
		paths = append(paths, path)
		return nil
	})
	for name, c := range p.Pending {
		if !c.Exists && (!configOnly || Config(name)) {
			paths = append(paths, name)
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths), err
}

func (p *Project) Propose(path, old, replacement string) (Change, error) {
	c, ok := p.Pending[path]
	if !ok {
		var err error
		c, err = p.disk(path)
		if err != nil {
			return c, err
		}
	}
	if old == "" {
		if (c.Exists || ok) && len(c.After) > 0 {
			return c, errors.New("existing file requires an exact, unique old string")
		}
	} else if !c.Exists && !ok {
		return c, errors.New("missing file. Use old as an empty string to create it or use create_resource")
	} else if strings.Count(string(c.After), old) != 1 {
		return c, errors.New("expected exactly one match, read the current file and retry")
	}
	if strings.ContainsRune(replacement, 0) || strings.Contains(replacement, "[REDACTED]") {
		return c, errors.New("binary or masked replacement refused")
	}
	next := replacement
	if old != "" {
		next = strings.Replace(string(c.After), old, replacement, 1)
	}
	if len(next) > MaxFile {
		return c, errors.New("file exceeds 512 KiB")
	}
	c.After = []byte(next)
	if Config(path) {
		if len(next) > 0 && !strings.HasSuffix(next, "\n") {
			c.After = append(c.After, '\n')
		}
		c.After = hclwrite.Format(c.After)
	}
	return c, nil
}

func (p *Project) Names() []string {
	var names []string
	for path := range p.Pending {
		names = append(names, path)
	}
	slices.Sort(names)
	return names
}
func patchLines(src []byte) []string {
	lines := slices.Collect(strings.Lines(string(src)))
	if n := len(lines); n > 0 && !strings.HasSuffix(lines[n-1], "\n") {
		lines[n-1] += "\n\\ No newline at end of file\n"
	}
	return lines
}
func (p *Project) Diff() string {
	var b strings.Builder
	for _, path := range p.Names() {
		c := p.Pending[path]
		from := "a/" + path
		if !c.Exists {
			from = "/dev/null"
		}
		diff, _ := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{A: patchLines(c.Before), B: patchLines(c.After), FromFile: from, ToFile: "b/" + path, Context: 3})
		b.WriteString(diff)
	}
	return b.String()
}

func (p *Project) Save() error {
	names := p.Names()
	for _, path := range names {
		if err := p.unchanged(path); err != nil {
			return err
		}
	}
	for _, path := range names {
		if err := p.write(path); err != nil {
			return fmt.Errorf("save stopped at %s (earlier files may be saved): %w", path, err)
		}
		delete(p.Pending, path)
	}
	return nil
}
func (p *Project) unchanged(path string) error {
	c := p.Pending[path]
	now, err := p.disk(path)
	if err != nil {
		return err
	}
	if c.Exists != now.Exists || c.Mode != now.Mode || !bytes.Equal(c.Before, now.Before) {
		return fmt.Errorf("%s changed on disk, discard and re-stage", path)
	}
	return nil
}
func (p *Project) write(path string) error {
	if err := p.unchanged(path); err != nil {
		return err
	}
	c := p.Pending[path]
	if err := p.Root.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(path), ".terra-"+rand.Text())
	f, err := p.Root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer p.Root.Remove(tmp)
	_, err = f.Write(c.After)
	if err == nil {
		err = f.Chmod(c.Mode)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if !c.Exists {
		return p.Root.Link(tmp, path)
	}
	return p.Root.Rename(tmp, path)
}
