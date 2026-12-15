package scan

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Cloud rulesets catch values that terraform validate accepts but the cloud
// rejects: instance types, VM sizes, machine types, engine versions.
var rulesets = map[string]string{
	"aws":     "github.com/terraform-linters/tflint-ruleset-aws",
	"azurerm": "github.com/terraform-linters/tflint-ruleset-azurerm",
	"google":  "github.com/terraform-linters/tflint-ruleset-google",
}

// Versions known to work, used when the latest release cannot be looked up.
var fallbackRulesetVersion = map[string]string{"aws": "0.50.0", "azurerm": "0.33.0", "google": "0.41.0"}

var resourcePrefixRE = regexp.MustCompile(`(?m)^\s*(?:resource|data)\s+"(aws|azurerm|google)_`)

var initMu sync.Mutex

// hasOwnTFLintConfig reports whether dir or a parent up to the repository
// root has a .tflint.hcl, which then wins over the managed one.
func hasOwnTFLintConfig(dir string) bool {
	for cur := dir; ; {
		if _, err := os.Stat(filepath.Join(cur, ".tflint.hcl")); err == nil {
			return true
		}
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return false
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
		cur = parent
	}
}

// providersIn lists the cloud rulesets a module needs.
func providersIn(dir string) []string {
	entries, _ := os.ReadDir(dir)
	seen := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".tf") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		for _, m := range resourcePrefixRE.FindAllStringSubmatch(string(data), -1) {
			seen[m[1]] = true
		}
	}
	var out []string
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// managedTFLintConfig writes (once) and initializes a TFLint config that
// enables the recommended Terraform rules and the cloud rulesets the module
// uses. It returns "" when nothing could be prepared; callers then run
// TFLint with its defaults.
func managedTFLintConfig(ctx context.Context, bin, dir string, env Env) string {
	providers := providersIn(dir)
	if env.CacheDir == "" {
		return ""
	}
	versions := rulesetVersions(ctx, env.CacheDir, providers)
	var b strings.Builder
	b.WriteString("# Managed by Terrafy. Add your own .tflint.hcl to the repository to replace it.\n")
	b.WriteString("plugin \"terraform\" {\n  enabled = true\n  preset  = \"recommended\"\n}\n")
	for _, p := range providers {
		v := versions[p]
		if v == "" {
			continue
		}
		fmt.Fprintf(&b, "\nplugin %q {\n  enabled = true\n  version = %q\n  source  = %q\n}\n", p, v, rulesets[p])
	}
	content := b.String()
	sum := sha256.Sum256([]byte(content))
	cfgDir := filepath.Join(env.CacheDir, "tflint", hex.EncodeToString(sum[:8]))
	cfg := filepath.Join(cfgDir, ".tflint.hcl")
	marker := filepath.Join(cfgDir, "initialized")
	failed := filepath.Join(cfgDir, "init-failed")
	if _, err := os.Stat(marker); err == nil {
		return cfg
	}
	// A failed init (offline, rate limited) is not tried again for an
	// hour: every gate round would wait for it.
	recentFailure := func() bool {
		st, err := os.Stat(failed)
		return err == nil && time.Since(st.ModTime()) < time.Hour
	}
	if recentFailure() {
		return ""
	}
	initMu.Lock()
	defer initMu.Unlock()
	if _, err := os.Stat(marker); err == nil {
		return cfg
	}
	if recentFailure() {
		return ""
	}
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		return ""
	}
	if err := os.WriteFile(cfg, []byte(content), 0o644); err != nil {
		return ""
	}
	// Plugins download from GitHub releases; a token avoids rate limits.
	ictx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	_, _, code, err := run(ictx, env, cfgDir, []string{"TMPDIR=/tmp"}, bin, "--init", "--config", cfg)
	if err != nil || code != 0 {
		if ctx.Err() == nil {
			_ = os.WriteFile(failed, []byte(time.Now().UTC().Format(time.RFC3339)), 0o644)
		}
		return ""
	}
	_ = os.Remove(failed)
	_ = os.WriteFile(marker, []byte(time.Now().UTC().Format(time.RFC3339)), 0o644)
	return cfg
}

// rulesetVersions resolves the newest release of each ruleset, cached for
// a week, with known versions as fallback.
func rulesetVersions(ctx context.Context, cacheDir string, providers []string) map[string]string {
	path := filepath.Join(cacheDir, "tflint", "versions.json")
	var cached struct {
		At       time.Time         `json:"at"`
		Versions map[string]string `json:"versions"`
	}
	if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &cached) == nil && time.Since(cached.At) < 7*24*time.Hour {
		out := map[string]string{}
		for _, p := range providers {
			out[p] = firstNonEmpty(cached.Versions[p], fallbackRulesetVersion[p])
		}
		return out
	}
	out := map[string]string{}
	all := map[string]string{}
	client := &http.Client{Timeout: 5 * time.Second}
	for p, repo := range rulesets {
		v := latestRelease(ctx, client, strings.TrimPrefix(repo, "github.com/"))
		all[p] = firstNonEmpty(v, fallbackRulesetVersion[p])
	}
	for _, p := range providers {
		out[p] = all[p]
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
		cached.At, cached.Versions = time.Now(), all
		if data, err := json.Marshal(cached); err == nil {
			_ = os.WriteFile(path, data, 0o644)
		}
	}
	return out
}

func latestRelease(ctx context.Context, client *http.Client, repo string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/"+repo+"/releases/latest", nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if tok := os.Getenv("GITHUB_TOKEN"); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var rel struct {
		TagName string `json:"tag_name"`
	}
	if json.NewDecoder(resp.Body).Decode(&rel) != nil {
		return ""
	}
	return strings.TrimPrefix(rel.TagName, "v")
}
