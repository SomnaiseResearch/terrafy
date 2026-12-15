package terraform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Runner executes terraform commands.
type Runner struct {
	Bin *Binary
	// PluginCacheDir is shared by all runs.
	PluginCacheDir string
	// Env is added to every command.
	Env []string
	// Timeout bounds each command.
	Timeout time.Duration
}

// Output is the result of one command.
type Output struct {
	Args     []string
	Stdout   string
	Stderr   string
	ExitCode int
	Duration time.Duration
}

// Combined returns stdout and stderr.
func (o *Output) Combined() string {
	s := strings.TrimRight(o.Stdout, "\n")
	if e := strings.TrimRight(o.Stderr, "\n"); e != "" {
		if s != "" {
			s += "\n"
		}
		s += e
	}
	return s
}

// Err returns an error for a non-zero exit.
func (o *Output) Err() error {
	if o.ExitCode == 0 {
		return nil
	}
	msg := strings.TrimSpace(o.Stderr)
	if msg == "" {
		msg = strings.TrimSpace(o.Stdout)
	}
	if len(msg) > 4000 {
		msg = msg[len(msg)-4000:]
	}
	return fmt.Errorf("%s %s exited with %d: %s", "terraform", strings.Join(o.Args, " "), o.ExitCode, msg)
}

// locks serializes commands per directory: two concurrent inits in one
// directory corrupt .terraform.
var (
	locksMu sync.Mutex
	locks   = map[string]*sync.Mutex{}
)

func dirLock(dir string) *sync.Mutex {
	locksMu.Lock()
	defer locksMu.Unlock()
	l, ok := locks[dir]
	if !ok {
		l = &sync.Mutex{}
		locks[dir] = l
	}
	return l
}

// RunOptions tune one invocation.
type RunOptions struct {
	// OnOutput streams output lines (may be nil).
	OnOutput func(string)
	// Env is added for this command only.
	Env []string
	// Stdin is fed to the process.
	Stdin []byte
	// Timeout overrides the runner timeout.
	Timeout time.Duration
}

// Run executes the binary in dir.
func (r *Runner) Run(ctx context.Context, dir string, args []string, o RunOptions) (*Output, error) {
	if r == nil || r.Bin == nil {
		return nil, ErrNotFound
	}
	l := dirLock(dir)
	l.Lock()
	defer l.Unlock()
	timeout := o.Timeout
	if timeout <= 0 {
		timeout = r.Timeout
	}
	if timeout <= 0 {
		timeout = 15 * time.Minute
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, r.Bin.Path, args...)
	cmd.Dir = dir
	env := append(os.Environ(),
		"TF_IN_AUTOMATION=1",
		"TF_INPUT=0",
		"CHECKPOINT_DISABLE=1",
		"NO_COLOR=1",
	)
	if r.PluginCacheDir != "" && os.Getenv("TF_PLUGIN_CACHE_DIR") == "" {
		_ = os.MkdirAll(r.PluginCacheDir, 0o755)
		env = append(env, "TF_PLUGIN_CACHE_DIR="+r.PluginCacheDir)
	}
	env = append(env, r.Env...)
	cmd.Env = append(env, o.Env...)
	if o.Stdin != nil {
		cmd.Stdin = bytes.NewReader(o.Stdin)
	}
	setPgid(cmd)
	var stdout, stderr bytes.Buffer
	if o.OnOutput != nil {
		cmd.Stdout = &lineWriter{buf: &stdout, fn: o.OnOutput}
		cmd.Stderr = &lineWriter{buf: &stderr, fn: o.OnOutput}
	} else {
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
	}
	start := time.Now()
	err := cmd.Run()
	out := &Output{Args: args, Stdout: stdout.String(), Stderr: stderr.String(), Duration: time.Since(start)}
	if cctx.Err() == context.DeadlineExceeded {
		out.ExitCode = -1
		out.Stderr += fmt.Sprintf("\n[timed out after %s]", timeout)
		return out, nil
	}
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			out.ExitCode = ee.ExitCode()
		} else {
			return out, err
		}
	}
	return out, nil
}

type lineWriter struct {
	mu  sync.Mutex
	buf *bytes.Buffer
	fn  func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf.Write(p)
	w.fn(string(p))
	return len(p), nil
}

// ScratchCacheEnv lets init link a provider from the plugin cache into a
// directory without lock file entries. Without it Terraform downloads the
// provider again and rewrites the shared cache entry in place, so another
// init that links the same entry at that moment sees a half-written
// binary (checksum mismatch, "Unrecognized remote plugin message"). Use it
// only for throwaway directories: their lock files record just the local
// platform's checksum.
const ScratchCacheEnv = "TF_PLUGIN_CACHE_MAY_BREAK_DEPENDENCY_LOCK_FILE=1"

var scratchCacheKey, _, _ = strings.Cut(ScratchCacheEnv, "=")

// cacheHolds reports whether the plugin cache already has some version of
// every provider the module in dir uses. Only then is writing the lock file
// first worth it: providers lock downloads each package to hash it, so for
// a provider that is not cached yet init would download it a second time,
// and there is no cache entry to protect.
func (r *Runner) cacheHolds(dir string) bool {
	m, err := ScanModule(dir)
	if err != nil {
		return false
	}
	sources := map[string]bool{}
	for _, req := range m.RequiredProviders {
		if req.Source != "" {
			sources[req.Source] = true
		}
	}
	for _, b := range append(append([]Block{}, m.Resources...), m.DataSources...) {
		if _, src := m.ProviderFor(b.Type, b.Provider); src != "" {
			sources[src] = true
		}
	}
	if len(sources) == 0 {
		return false
	}
	for src := range sources {
		parts := strings.Split(src, "/")
		if len(parts) == 2 {
			parts = append([]string{"registry.terraform.io"}, parts...)
		}
		entries, err := os.ReadDir(filepath.Join(append([]string{r.PluginCacheDir}, parts...)...))
		if err != nil || len(entries) == 0 {
			return false
		}
	}
	return true
}

// InitScratch initializes a throwaway directory (schema loading, mocked
// plans, copies) without a backend, linking providers from the cache.
func (r *Runner) InitScratch(ctx context.Context, dir string, onOutput func(string)) (*Output, error) {
	return r.Run(ctx, dir, []string{"init", "-input=false", "-no-color", "-backend=false"}, RunOptions{OnOutput: onOutput, Env: []string{ScratchCacheEnv}})
}

// Init runs init. backend=false keeps remote backends out of it.
//
// Without a lock file, Terraform downloads every provider again and
// rewrites the shared plugin cache entry in place, which breaks other
// terraform processes that use it at that moment. So a directory without
// lock file gets one first (terraform providers lock fetches checksums
// without touching the cache); init then links the cached package. If
// that fails (no registry access, mirrors), init runs as before.
func (r *Runner) Init(ctx context.Context, dir string, backend, upgrade bool, onOutput func(string)) (*Output, error) {
	if r.PluginCacheDir != "" && !upgrade && os.Getenv(scratchCacheKey) == "" {
		if _, err := os.Stat(filepath.Join(dir, ".terraform.lock.hcl")); errors.Is(err, fs.ErrNotExist) && r.cacheHolds(dir) {
			_, _ = r.Run(ctx, dir, []string{"providers", "lock"}, RunOptions{OnOutput: onOutput})
		}
	}
	args := []string{"init", "-input=false", "-no-color"}
	if !backend {
		args = append(args, "-backend=false")
	}
	if upgrade {
		args = append(args, "-upgrade")
	}
	return r.Run(ctx, dir, args, RunOptions{OnOutput: onOutput})
}
