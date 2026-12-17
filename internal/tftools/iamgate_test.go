package tftools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
)

func TestIAMFindings(t *testing.T) {
	root := t.TempDir()
	data, err := os.ReadFile(filepath.Join("..", "iamsim", "testdata", "workloads", "main.tf"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.tf"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	g := &Gate{E: NewEngine(root, t.TempDir(), config.Defaults(), nil)}
	found, checked, _, _ := g.iamFindings(root, []string{filepath.Join(root, "main.tf")})
	if !checked {
		t.Fatal("no workloads checked")
	}
	blocking := 0
	var texts []string
	for _, f := range found {
		if f.blocking {
			blocking++
		}
		if f.relay == f.blocking {
			t.Errorf("a note must reach the user, a blocking finding is fixed instead: %+v", f)
		}
		texts = append(texts, f.text)
	}
	all := strings.Join(texts, "\n")
	if blocking != 1 || !strings.Contains(all, "iam: aws_sfn_state_machine.flow hands aws_iam_role.states to states.amazonaws.com") ||
		!strings.Contains(all, "sqs:DeleteMessage on aws_sqs_queue.orders, which Lambda needs to read from the queue. Grant it in the role's policy, unless a policy outside this module does. Check with tf_iam_simulate.") {
		t.Fatalf("%d blocking:\n%s", blocking, all)
	}
	if status, detail := iamStage(found); status != "fail" || detail != "1 role(s) a service cannot assume" {
		t.Errorf("stage %s %s", status, detail)
	}
	// A turn that changed another file hears nothing about these.
	if found, _, _, _ := g.iamFindings(root, []string{filepath.Join(root, "outputs.tf")}); len(found) != 0 {
		t.Errorf("findings outside the turn's files: %v", found)
	}
}

func TestNetworkFindings(t *testing.T) {
	root := t.TempDir()
	data, err := os.ReadFile(filepath.Join("..", "iamsim", "testdata", "network", "main.tf"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.tf"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	g := &Gate{E: NewEngine(root, t.TempDir(), config.Defaults(), nil)}
	_, _, net, checked := g.iamFindings(root, []string{filepath.Join(root, "main.tf")})
	if !checked || len(net) != 6 {
		t.Fatalf("checked %v, %d findings: %+v", checked, len(net), net)
	}
	for _, f := range net {
		if f.blocking || !f.relay || !strings.HasPrefix(f.text, "network: ") {
			t.Errorf("%+v", f)
		}
	}
}
