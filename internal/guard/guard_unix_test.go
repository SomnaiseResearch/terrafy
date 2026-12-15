//go:build !windows

package guard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/shellsafe"
)

// TestGuardStopsScriptedApply builds terrafy, puts a fake terraform on the
// PATH and runs a script that calls it: the plan runs, the apply does not.
func TestGuardStopsScriptedApply(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	tmp, err := os.MkdirTemp("/tmp", "tg")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmp)
	exe := filepath.Join(tmp, "terrafy")
	build := exec.Command("go", "build", "-o", exe, "../../cmd/terrafy")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	bin := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(tmp, "ran")
	fake := "#!/bin/sh\necho \"REAL $*\" >> " + marker + "\n"
	if err := os.WriteFile(filepath.Join(bin, "terraform"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	var asked []string
	srv, err := StartWith(filepath.Join(tmp, "run"), exe, func(ctx context.Context, req Request) Response {
		asked = append(asked, strings.Join(req.Args, " "))
		an := shellsafe.Analyze(CommandLine(req.Tool, req.Args), shellsafe.Options{})
		if an.Risk >= shellsafe.Dangerous {
			return Response{Reason: "refused in the test"}
		}
		return Response{Allow: true}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	script := filepath.Join(tmp, "deploy.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nterraform plan -out=x\nterraform apply -auto-approve\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", script)
	cmd.Env = append(os.Environ(), srv.Env(bin+":"+os.Getenv("PATH"))...)
	out, _ := cmd.CombinedOutput()
	data, _ := os.ReadFile(marker)
	if !strings.Contains(string(data), "REAL plan -out=x") {
		t.Fatalf("the plan did not run: %q, output %s", data, out)
	}
	if strings.Contains(string(data), "apply") {
		t.Fatalf("the scripted apply ran: %q", data)
	}
	if !strings.Contains(string(out), "was not run") || len(asked) != 2 {
		t.Fatalf("output %s, asked %v", out, asked)
	}
}

func TestOfflineRefusesWhatNeedsApproval(t *testing.T) {
	if offline("terraform", []string{"apply"}).Allow || offline("terraform", []string{"state", "rm", "x"}).Allow {
		t.Error("without a session, a change was allowed")
	}
	if !offline("terraform", []string{"plan"}).Allow {
		t.Error("without a session, a plan was refused")
	}
}
