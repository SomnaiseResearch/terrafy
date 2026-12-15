package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/brand"
)

// reviewRepo is a git repository for review tests: main holds the base and
// a branch the change. git runs without the user's or the system's
// configuration.
type reviewRepo struct {
	t   *testing.T
	dir string
}

func newReviewRepo(t *testing.T) *reviewRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@example.com")
	r := &reviewRepo{t: t, dir: t.TempDir()}
	r.git("init", "-q", "-b", "main")
	return r
}

func (r *reviewRepo) git(args ...string) {
	r.t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", r.dir}, args...)...).CombinedOutput(); err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (r *reviewRepo) write(rel, content string) {
	r.t.Helper()
	path := filepath.Join(r.dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *reviewRepo) commit(msg string) {
	r.t.Helper()
	r.git("add", "-A")
	r.git("commit", "-q", "-m", msg)
}

// review runs terrafy review in dir, with the gate stages that run
// terraform, scanners or downloads turned off, and returns the summary.
func review(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	home := t.TempDir()
	cfg := "[gate]\nvalidate = false\nlint = false\nsecurity = false\nmock_plan = \"off\"\n"
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(brand.EnvVar("HOME"), home)
	t.Chdir(dir)
	return execCmd(newReviewCmd(), args...)
}

// TestReviewFromSubdirectory: git names the changed files relative to the
// top level, so review finds the same modules from every directory.
func TestReviewFromSubdirectory(t *testing.T) {
	r := newReviewRepo(t)
	r.write("modules/app/main.tf", "output \"name\" {\n  value = \"app\"\n}\n")
	r.commit("base")
	r.git("checkout", "-q", "-b", "change")
	r.write("modules/app/main.tf", "output \"name\" {\n  value = \"web\"\n}\n")
	r.commit("change")
	fromTop, err := review(t, r.dir, "--base", "main")
	if err != nil || !strings.Contains(fromTop, "### ✅ `modules/app`") {
		t.Fatalf("from the top level: %v\n%s", err, fromTop)
	}
	fromSub, err := review(t, filepath.Join(r.dir, "modules", "app"), "--base", "main")
	if err != nil || fromSub != fromTop {
		t.Fatalf("from modules/app: %v\n%s\nfrom the top level:\n%s", err, fromSub, fromTop)
	}
}

// TestReviewReportsDeletedModule: a module the branch deletes with all its
// files is in the summary, with every object it managed at the base, as
// renamed resources are.
func TestReviewReportsDeletedModule(t *testing.T) {
	r := newReviewRepo(t)
	r.write("modules/logs/main.tf", "resource \"aws_s3_bucket\" \"logs\" {\n  bucket = \"logs\"\n}\n\nmodule \"alarms\" {\n  source = \"./alarms\"\n}\n")
	r.write("modules/logs/versioning.tf", "resource \"aws_s3_bucket_versioning\" \"logs\" {\n  bucket = aws_s3_bucket.logs.id\n  versioning_configuration {\n    status = \"Enabled\"\n  }\n}\n\ndata \"aws_caller_identity\" \"me\" {}\n")
	r.write("modules/notes/main.tf", "output \"name\" {\n  value = \"notes\"\n}\n")
	r.commit("base")
	r.git("checkout", "-q", "-b", "change")
	r.git("rm", "-q", "-r", "modules")
	r.commit("delete")
	out, err := review(t, r.dir, "--base", "main")
	if err != nil {
		t.Fatalf("review: %v\n%s", err, out)
	}
	for _, want := range []string{
		"### ⚠️ `modules/logs` (deleted)\n\n**⚠️ Would destroy existing objects**",
		"- `aws_s3_bucket.logs`\n- `aws_s3_bucket_versioning.logs`\n- `module.alarms` and every object in it\n",
		"### ✅ `modules/notes` (deleted)\n\nThis branch deletes the module. It declared no resources",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "No Terraform files changed") || strings.Contains(out, "aws_caller_identity") {
		t.Errorf("deleted modules reported as no change, or a data source as destroyed:\n%s", out)
	}
}
