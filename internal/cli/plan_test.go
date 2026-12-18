package cli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/brand"
)

// TestPlanExclude plans terraform_data with an exclusion: what depends on
// the excluded resource is left out too, and both are named.
func TestPlanExclude(t *testing.T) {
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("terraform not installed")
	}
	dir := t.TempDir()
	src := "resource \"terraform_data\" \"a\" {\n  input = \"a\"\n}\nresource \"terraform_data\" \"b\" {\n  input = terraform_data.a.output\n}\nresource \"terraform_data\" \"c\" {\n  input = \"c\"\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	stderr := captureStderr(t, func() {
		out, err := runCmd(t, newRoot(), "plan", dir, "--exclude", "terraform_data.a", "--json")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if !strings.Contains(out, `"create": 1`) {
			t.Errorf("only c is planned:\n%s", out)
		}
	})
	if !strings.Contains(stderr, "Planned 1 of 3 resources with -target. Excluded: terraform_data.a. Also left out because they depend on an excluded resource: terraform_data.b.") {
		t.Errorf("stderr:\n%s", stderr)
	}
	if _, err := runCmd(t, newRoot(), "plan", dir, "--exclude", "aws_instance.nope"); err == nil || !strings.Contains(err.Error(), "matches no resource") {
		t.Errorf("an exclusion that matches nothing: %v", err)
	}
}

// captureStderr returns what f writes to the process's stderr.
func captureStderr(t *testing.T, f func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	done := make(chan string)
	go func() {
		var b strings.Builder
		buf := make([]byte, 4096)
		for {
			n, err := r.Read(buf)
			b.Write(buf[:n])
			if err != nil {
				break
			}
		}
		done <- b.String()
	}()
	f()
	os.Stderr = old
	w.Close()
	return <-done
}

// credentialFailure is how the AWS provider fails without credentials
// outside AWS: after the instance metadata service timed out.
const credentialFailure = "Error: No valid credential sources found\n\n" +
	"Error: failed to refresh cached credentials, no EC2 IMDS role found, operation error ec2imds: GetMetadata, request canceled, context deadline exceeded\n"

// fakeTerraform configures a Terrafy home whose terraform fails every plan
// like the AWS provider without credentials, except a plan with the
// endpoint offline plans set, and logs each call with that endpoint.
func fakeTerraform(t *testing.T) (log string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake terraform is a shell script")
	}
	dir := t.TempDir()
	log = filepath.Join(dir, "calls.log")
	script := "#!/bin/sh\n" +
		"echo \"$1 ${AWS_ENDPOINT_URL:-}\" >> '" + log + "'\n" +
		"case \"$1\" in\n" +
		"version) echo '{\"terraform_version\":\"1.13.1\"}' ;;\n" +
		"plan)\n" +
		"  if [ \"${AWS_ENDPOINT_URL:-}\" = \"http://127.0.0.1:9\" ]; then echo 'No changes.'; exit 0; fi\n" +
		"  printf '%s' '" + credentialFailure + "' >&2; exit 1 ;;\n" +
		"show) echo '{\"format_version\":\"1.2\",\"terraform_version\":\"1.13.1\"}' ;;\n" +
		"esac\n"
	bin := filepath.Join(dir, "terraform")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[terraform]\nbinary = \""+bin+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(brand.EnvVar("HOME"), home)
	return log
}

// TestPlanWithoutCredentials: a plan that finds no credentials still runs
// first (they may come from an instance role), then plans offline against
// a local state. Without one it says once what is missing and what works
// without credentials, instead of repeating Terraform's error.
func TestPlanWithoutCredentials(t *testing.T) {
	module := func(t *testing.T, src string, state bool) string {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, ".terraform"), 0o755); err != nil {
			t.Fatal(err)
		}
		if state {
			st := `{"version":4,"terraform_version":"1.13.1","serial":1,"lineage":"x","outputs":{},"resources":[]}`
			if err := os.WriteFile(filepath.Join(dir, "terraform.tfstate"), []byte(st), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	const bucket = "resource \"aws_s3_bucket\" \"b\" {\n  bucket = \"b\"\n}\n"
	plan := func(t *testing.T, dir string) (stdout, stderr string, err error) {
		t.Helper()
		stderr = captureStderr(t, func() {
			stdout, err = execCmd(newPlanCmd(), dir)
		})
		return stdout, stderr, err
	}
	realPlanFirst := func(t *testing.T, log string) {
		t.Helper()
		data, _ := os.ReadFile(log)
		var calls []string
		for _, c := range strings.Split(string(data), "\n") {
			calls = append(calls, strings.TrimSpace(c))
		}
		if !slices.Contains(calls, "plan") {
			t.Errorf("no plan with the environment's credentials ran first: %q", calls)
		}
	}

	t.Run("with a local state", func(t *testing.T) {
		log := fakeTerraform(t)
		_, stderr, err := plan(t, module(t, bucket, true))
		if err != nil {
			t.Fatalf("%v\n%s", err, stderr)
		}
		if !strings.Contains(stderr, "No cloud credentials: planned offline against terraform.tfstate") {
			t.Errorf("stderr:\n%s", stderr)
		}
		realPlanFirst(t, log)
	})

	t.Run("without a local state", func(t *testing.T) {
		log := fakeTerraform(t)
		dir := module(t, bucket, false)
		_, stderr, err := plan(t, dir)
		if err == nil {
			t.Fatal("a plan without credentials and state succeeded")
		}
		var ee exitError
		if errors.As(err, &ee) {
			t.Fatalf("an error, exit 1, not %v", err)
		}
		msg := err.Error()
		for _, want := range []string{
			"terraform plan could not authenticate with the cloud (Terraform's error is above), and there is no local terraform.tfstate to plan offline against.",
			"terrafy diff " + dir + " --base origin/main",
			"terrafy check " + dir,
		} {
			if !strings.Contains(msg, want) {
				t.Errorf("missing %q in %q", want, msg)
			}
		}
		if strings.Contains(msg, "No valid credential sources") || strings.Count(stderr, "No valid credential sources") != 1 {
			t.Errorf("Terraform's error must show once, on stderr:\nerror: %s\nstderr:\n%s", msg, stderr)
		}
		realPlanFirst(t, log)
	})

	t.Run("with a state the offline plan cannot use", func(t *testing.T) {
		fakeTerraform(t)
		rg := "resource \"azurerm_resource_group\" \"rg\" {\n  name     = \"rg\"\n  location = \"westeurope\"\n}\n"
		_, _, err := plan(t, module(t, rg, true))
		if err == nil || !strings.Contains(err.Error(), "and the offline plan against terraform.tfstate is not possible: offline plans support AWS only, this module uses hashicorp/azurerm.") {
			t.Errorf("got %v", err)
		}
	})
}
