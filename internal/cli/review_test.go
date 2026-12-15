package cli

import (
	"errors"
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

// quietGate gives the test a Terrafy home whose quality gate leaves out the
// stages that run terraform, scanners or downloads.
func quietGate(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	cfg := "[gate]\nvalidate = false\nlint = false\nsecurity = false\nmock_plan = \"off\"\n"
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(brand.EnvVar("HOME"), home)
}

// review runs terrafy review in dir with a quiet gate and returns the
// summary.
func review(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	quietGate(t)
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

// TestReviewSuppressionNoteIsForPeople: a suppression the branch adds asks
// the reviewer to check its reason; "make sure the user agrees" is for
// the agent.
func TestReviewSuppressionNoteIsForPeople(t *testing.T) {
	r := newReviewRepo(t)
	r.write("main.tf", "resource \"terraform_data\" \"site\" {\n  input = \"www\"\n}\n")
	r.commit("base")
	r.git("checkout", "-q", "-b", "change")
	r.write("main.tf", "# terrafy:ignore:TFY-AWS-007 static website bucket, public by design\nresource \"terraform_data\" \"site\" {\n  input = \"www\"\n}\n")
	r.commit("accept")
	out, err := review(t, r.dir, "--base", "main")
	want := "- suppression: main.tf:1 terrafy:ignore:TFY-AWS-007 (reason: static website bucket, public by design). Check that the reason holds.\n"
	if err != nil || !strings.Contains(out, want) || strings.Contains(out, "user agrees") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestReviewExplainsGitProblems: review says what is wrong with the
// repository or --base instead of "git merge-base ...: exit status 128".
func TestReviewExplainsGitProblems(t *testing.T) {
	r := newReviewRepo(t)
	expect := func(dir, want string, args ...string) {
		t.Helper()
		if _, err := review(t, dir, args...); err == nil || err.Error() != want {
			t.Errorf("review %v in %s: got %v, want %q", args, dir, err, want)
		}
	}
	expect(r.dir, "the repository has no commits yet, so there is no branch to compare with --base")
	r.write("main.tf", "output \"name\" {\n  value = \"app\"\n}\n")
	r.commit("base")
	expect(r.dir, "--base origin/main does not exist: this repository has no remotes, so pass a local branch, for example --base main")
	expect(r.dir, "--base nope is not a branch, tag or commit of this repository", "--base", "nope")
	r.git("remote", "add", "origin", "https://example.com/r.git")
	expect(r.dir, "--base origin/main does not exist here: run git fetch origin, or pass another branch with --base")
	outside := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(outside))
	expect(outside, "terrafy review compares a branch with --base, so it runs in a git repository, and this directory is not in one")
}

// TestReviewChecksTheModuleInterface: a branch that changes a module's
// interface gets a Module interface section, and the callers in the
// repository that would fail make the review block.
func TestReviewChecksTheModuleInterface(t *testing.T) {
	r := newReviewRepo(t)
	r.write("modules/network/main.tf", `variable "subnet_ids" {
  type        = list(string)
  description = "Subnets"
}

variable "cidr" {
  type        = string
  description = "VPC range"
  default     = "10.0.0.0/16"
}

output "vpc_id" {
  description = "The VPC"
  value       = "vpc-1"
}
`)
	r.write("envs/prod/main.tf", `module "network" {
  source     = "../../modules/network"
  subnet_ids = ["subnet-1"]
}

output "vpc" {
  description = "The VPC of prod"
  value       = module.network.vpc_id
}
`)
	r.commit("base")
	r.git("checkout", "-q", "-b", "change")
	r.write("modules/network/main.tf", `variable "az_count" {
  type        = number
  description = "Zones"
}

variable "cidr" {
  type        = string
  description = "VPC range"
  default     = "10.1.0.0/16"
}
`)
	r.commit("interface")
	out, err := review(t, r.dir, "--base", "main")
	var ee exitError
	if !errors.As(err, &ee) || ee.code != 2 {
		t.Fatalf("exit: %v\n%s", err, out)
	}
	for _, want := range []string{
		"**Module interface**",
		"- ❌ `envs/prod/main.tf:1` module `network` sets `subnet_ids`, which the module no longer has",
		"- ❌ `envs/prod/main.tf:1` module `network` does not set `az_count`, which the module now requires",
		"- ❌ `envs/prod/main.tf:8` reads `module.network.vpc_id`, an output the module no longer has",
		"- 💥 variable `subnet_ids` was removed: callers that set it fail",
		"- 💥 new variable `az_count` has no default: every caller must set it",
		"- 💥 output `vpc_id` was removed: callers that read it fail",
		"- ⚠️ variable `cidr` changed its default from `\"10.0.0.0/16\"` to `\"10.1.0.0/16\"`",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}

// TestReviewChecksModulesOfChangedVarsAndTests: a branch that only changes
// a module's variable file, lock file or test file still gets that module
// checked; before, review saw no Terraform change.
func TestReviewChecksModulesOfChangedVarsAndTests(t *testing.T) {
	r := newReviewRepo(t)
	r.write("envs/prod/main.tf", "variable \"size\" {\n  type        = number\n  description = \"Size\"\n}\n")
	r.write("envs/prod/prod.tfvars", "size = 1\n")
	r.write("modules/db/main.tf", "variable \"name\" {\n  type        = string\n  description = \"Name\"\n}\n")
	r.write("modules/db/tests/db.tftest.hcl", "run \"plan\" {\n  command = plan\n}\n")
	r.commit("base")
	r.git("checkout", "-q", "-b", "change")
	r.write("envs/prod/prod.tfvars", "size = 3\n")
	r.write("modules/db/tests/db.tftest.hcl", "run \"plan\" {\n  command = plan\n  variables {\n    name = \"x\"\n  }\n}\n")
	r.commit("vars and tests")
	out, err := review(t, r.dir, "--base", "main")
	if err != nil {
		t.Fatalf("review: %v\n%s", err, out)
	}
	if strings.Contains(out, "No Terraform files changed") || !strings.Contains(out, "`envs/prod`") || !strings.Contains(out, "`modules/db`") {
		t.Fatalf("modules of changed variable and test files were not checked:\n%s", out)
	}
}
