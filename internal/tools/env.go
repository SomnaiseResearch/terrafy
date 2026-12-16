package tools

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Progress is a live update from a running tool, e.g. command output.
type Progress struct {
	CallID string
	Text   string
}

// Question is asked by the ask_user tool.
type Question struct {
	Text    string
	Options []string
}

// PostWriteHook runs after a tool wrote a file and may return notes for the
// model, e.g. formatting or syntax diagnostics for Terraform files.
type PostWriteHook func(ctx context.Context, absPath string) (notes string)

// Env is the shared context every tool call receives.
type Env struct {
	// Root is the project root; WorkDir the directory commands start in.
	Root    string
	WorkDir string

	Files       *FileTracker
	Checkpoints *Checkpoints
	Todos       *TodoList
	// Shells are the background commands of the session; nil where
	// commands cannot run in the background.
	Shells *Shells

	// Emit streams progress to the UI. Never nil once the agent set it up.
	Emit func(Progress)
	// CallID is the id of the tool call being executed.
	CallID string
	// Ask asks the user a question (nil in headless mode).
	Ask func(ctx context.Context, q Question) (string, error)
	// PostWrite runs after file writes.
	PostWrite PostWriteHook
	// ExtraEnv is added to the environment of executed commands.
	ExtraEnv []string
	// ShellEnv is added to the environment of shell commands only (the
	// terraform guard's PATH).
	ShellEnv []string
	// OutputLimit caps tool output sent to the model.
	OutputLimit int
	// Redact removes secrets from text that goes to the model.
	Redact func(string) string
	// Allowed lists directories outside Root that tools may use without
	// asking, such as Terrafy's saved plans and sandbox copies.
	Allowed []string
	// Protected reports whether a path is protected (state, credentials,
	// keys); tools that print file contents in bulk skip such files.
	Protected func(abs string) bool
	// Sandbox, when set, confines shell commands at the operating system
	// level (see ShellSandbox).
	Sandbox *ShellSandbox
}

// WithCall returns a copy of env bound to one tool call.
func (e *Env) WithCall(id string) *Env {
	c := *e
	c.CallID = id
	return &c
}

// Resolve turns a model-supplied path into an absolute path and reports
// whether it lies inside the project root.
func (e *Env) Resolve(p string) (abs string, inside bool) {
	if p == "" {
		p = "."
	}
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, p[2:])
		}
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(e.WorkDir, p)
	}
	abs = filepath.Clean(p)
	inside = e.Within(abs)
	// A symlink inside the project may point anywhere, also to a file that
	// does not exist yet (writing through it creates the target): the path
	// is inside only when its target is.
	if inside {
		real, ok := realPath(abs)
		switch {
		case !ok:
			inside = false
		case real != abs:
			inside = withinResolved(e, real)
		}
	}
	return abs, inside
}

// realPath resolves the symlinks in abs, also for a path that does not
// exist yet: the deepest existing ancestor is resolved and the rest
// appended. A dangling symlink does not resolve (ok is false): writing
// through it would create its target, wherever that is.
func realPath(abs string) (string, bool) {
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real, true
	}
	if _, err := os.Lstat(abs); err == nil {
		return "", false
	}
	parent := filepath.Dir(abs)
	if parent == abs {
		return abs, true
	}
	rp, ok := realPath(parent)
	if !ok {
		return "", false
	}
	return filepath.Join(rp, filepath.Base(abs)), true
}

// withinResolved is Within for a resolved path: it also compares with
// the resolved project and allowed directories (on macOS /tmp and /var
// are links into /private).
func withinResolved(e *Env, real string) bool {
	if e.Within(real) {
		return true
	}
	for _, d := range append([]string{e.Root}, e.Allowed...) {
		if rd, err := filepath.EvalSymlinks(d); err == nil && under(rd, real) {
			return true
		}
	}
	return false
}

// RealPaths returns abs and, when symlinks lead elsewhere, the path they
// lead to (for a dangling link its target as written): both are checked
// against the protected patterns and rules.
func (e *Env) RealPaths(abs string) []string {
	if real, ok := realPath(abs); ok {
		if real != abs {
			return []string{abs, real}
		}
		return []string{abs}
	}
	if target, err := os.Readlink(abs); err == nil {
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(abs), target)
		}
		return []string{abs, filepath.Clean(target)}
	}
	return []string{abs}
}

// Within reports whether an absolute path lies inside the project root or
// one of the allowed directories, or is a scratch file directly in a
// system temp directory (/tmp/plan.log).
func (e *Env) Within(abs string) bool {
	if under(e.Root, abs) || scratchFile(abs) {
		return true
	}
	for _, d := range e.Allowed {
		if under(d, abs) {
			return true
		}
	}
	return false
}

func under(dir, abs string) bool {
	if dir == "" {
		return false
	}
	rel, err := filepath.Rel(dir, abs)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Rel returns a root-relative path for display.
func (e *Env) Rel(abs string) string {
	if rel, err := filepath.Rel(e.Root, abs); err == nil && !strings.HasPrefix(rel, "..") {
		return rel
	}
	return abs
}

// Limit trims text to the output limit, keeping the head and the tail.
func (e *Env) Limit(s string) string {
	if e.Redact != nil {
		s = e.Redact(s)
	}
	limit := e.OutputLimit
	if limit <= 0 {
		limit = 30000
	}
	if len(s) <= limit {
		return s
	}
	head := limit * 2 / 3
	tail := limit - head
	return s[:head] + fmt.Sprintf("\n\n[... %d characters omitted ...]\n\n", len(s)-head-tail) + s[len(s)-tail:]
}

// FileTracker remembers which files the model has read, so writes to files
// that changed on disk since can be refused.
type FileTracker struct {
	mu   sync.Mutex
	seen map[string]fileStamp
}

type fileStamp struct {
	mod  time.Time
	size int64
	hash [32]byte
}

// NewFileTracker creates an empty tracker.
func NewFileTracker() *FileTracker { return &FileTracker{seen: map[string]fileStamp{}} }

// MarkRead records the current state of a file.
func (t *FileTracker) MarkRead(abs string) {
	st, err := os.Stat(abs)
	if err != nil {
		return
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.seen[abs] = fileStamp{mod: st.ModTime(), size: st.Size(), hash: sha256.Sum256(data)}
}

// ErrNotRead is returned when a file is written without being read first.
var ErrNotRead = errors.New("file has not been read in this session; read it before changing it")

// ErrStale is returned when a file changed on disk after it was read.
var ErrStale = errors.New("file changed on disk since it was last read; read it again before changing it")

// CheckFresh verifies that an existing file was read and has not changed.
func (t *FileTracker) CheckFresh(abs string) error {
	st, err := os.Stat(abs)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	t.mu.Lock()
	stamp, ok := t.seen[abs]
	t.mu.Unlock()
	if !ok {
		return ErrNotRead
	}
	if st.ModTime().Equal(stamp.mod) && st.Size() == stamp.size {
		return nil
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return err
	}
	if sha256.Sum256(data) == stamp.hash {
		return nil
	}
	return ErrStale
}

// Checkpoints keeps the original content of files changed in each turn so
// the user can undo the agent's edits.
type Checkpoints struct {
	mu    sync.Mutex
	turns []map[string]*[]byte // nil pointer: file did not exist
	// tree holds the Terraform files of the project when the current turn
	// began, also those the shell changes later; nil when there were too
	// many to keep.
	tree map[string][]byte
}

// Limits of the turn's Terraform snapshot: beyond them the snapshot is
// skipped and the per-file originals are what the turn knows.
const (
	treeMaxFiles   = 5000
	treeMaxBytes   = 32 << 20
	treeMaxEntries = 50000
)

// treeSkip are directories the snapshot does not enter.
var treeSkip = map[string]bool{".terraform": true, ".git": true, ".terrafy": true, "node_modules": true, ".terragrunt-cache": true, "vendor": true}

// IsTerraformFile reports whether Terraform reads a file of this name:
// configuration, variables, tests, mocks or the lock file.
func IsTerraformFile(name string) bool {
	for _, suffix := range []string{".tf", ".tf.json", ".tfvars", ".tfvars.json", ".tftest.hcl", ".tftest.json", ".tfmock.hcl", ".tfmock.json"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return name == ".terraform.lock.hcl"
}

// SnapshotTree keeps the Terraform files below root as they are when the
// turn begins, so the turn's start is known for files the shell moves,
// deletes or rewrites too. A tree beyond the limits is not kept.
func (c *Checkpoints) SnapshotTree(root string) {
	tree := map[string][]byte{}
	entries, size := 0, 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		entries++
		if entries > treeMaxEntries {
			return errTreeTooBig
		}
		if d.IsDir() {
			if path != root && treeSkip[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !IsTerraformFile(d.Name()) {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		size += len(data)
		if len(tree) >= treeMaxFiles || size > treeMaxBytes {
			return errTreeTooBig
		}
		tree[path] = data
		return nil
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.tree = nil
		return
	}
	c.tree = tree
}

var errTreeTooBig = errors.New("too many Terraform files for a snapshot")

// Tree returns the Terraform files below the root when the current turn
// began; ok is false when no snapshot was kept.
func (c *Checkpoints) Tree() (map[string][]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tree == nil {
		return nil, false
	}
	out := make(map[string][]byte, len(c.tree))
	for k, v := range c.tree {
		out[k] = v
	}
	return out, true
}

// NewCheckpoints creates an empty store.
func NewCheckpoints() *Checkpoints { return &Checkpoints{} }

// BeginTurn starts a new checkpoint.
func (c *Checkpoints) BeginTurn() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.turns = append(c.turns, map[string]*[]byte{})
}

// Snapshot saves the file's content before its first change in the turn.
func (c *Checkpoints) Snapshot(abs string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.turns) == 0 {
		c.turns = append(c.turns, map[string]*[]byte{})
	}
	cur := c.turns[len(c.turns)-1]
	if _, ok := cur[abs]; ok {
		return
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		cur[abs] = nil
		return
	}
	cur[abs] = &data
}

// ErrNothingToUndo says no turn changed a file since the last undo.
var ErrNothingToUndo = errors.New("nothing to undo")

// Undo restores the files of the most recent turn that changed something and
// returns their paths, the removed ones included.
func (c *Checkpoints) Undo() ([]string, error) {
	restored, removed, err := c.UndoTurn()
	return append(restored, removed...), err
}

// UndoTurn undoes the most recent turn that changed something: files it
// changed get their old content back (restored), files it created are
// removed (removed).
func (c *Checkpoints) UndoTurn() (restored, removed []string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for len(c.turns) > 0 {
		last := c.turns[len(c.turns)-1]
		c.turns = c.turns[:len(c.turns)-1]
		if len(last) == 0 {
			continue
		}
		for path, data := range last {
			if data == nil {
				if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return restored, removed, err
				}
				removed = append(removed, path)
			} else {
				if err := os.WriteFile(path, *data, 0o644); err != nil {
					return restored, removed, err
				}
				restored = append(restored, path)
			}
		}
		return restored, removed, nil
	}
	return nil, nil, ErrNothingToUndo
}

// OriginalsIn returns the files directly inside dir that changed in the
// current turn, with their content from before the change (nil: the file
// did not exist).
func (c *Checkpoints) OriginalsIn(dir string) map[string]*string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]*string{}
	if len(c.turns) == 0 {
		return out
	}
	for path, data := range c.turns[len(c.turns)-1] {
		if filepath.Dir(path) != filepath.Clean(dir) {
			continue
		}
		if data == nil {
			out[path] = nil
			continue
		}
		s := string(*data)
		out[path] = &s
	}
	return out
}

// Originals returns every file changed in the current turn with its
// content from before the change (nil: the file did not exist).
func (c *Checkpoints) Originals() map[string]*string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]*string{}
	if len(c.turns) == 0 {
		return out
	}
	for path, data := range c.turns[len(c.turns)-1] {
		if data == nil {
			out[path] = nil
			continue
		}
		s := string(*data)
		out[path] = &s
	}
	return out
}

// Original returns a file's content from before its first change in the
// current turn. tracked is false when the file was not changed this turn.
func (c *Checkpoints) Original(abs string) (content string, existed, tracked bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.turns) == 0 {
		return "", false, false
	}
	data, ok := c.turns[len(c.turns)-1][abs]
	if !ok {
		return "", false, false
	}
	if data == nil {
		return "", false, true
	}
	return string(*data), true, true
}

// scratchTemp are the shared temp directories agents write scratch files
// to.
var scratchTemp = map[string]bool{"/tmp": true, "/private/tmp": true, "/var/tmp": true, "/private/var/tmp": true}

// scratchFile reports whether abs is a file directly in a shared temp
// directory: commands write logs and plans there. Listing or searching
// those directories, or paths deeper inside them (other programs' and
// projects' work), is still outside the project.
func scratchFile(abs string) bool {
	if !scratchTemp[filepath.Dir(abs)] {
		return false
	}
	st, err := os.Stat(abs)
	return err != nil || !st.IsDir() // a new file, or an existing one
}
