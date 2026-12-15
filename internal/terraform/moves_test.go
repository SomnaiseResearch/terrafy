package terraform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTF(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, src := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func risksOf(t *testing.T, dir string, ex Existing) []string {
	t.Helper()
	rs, err := DestroyRisks(dir, ex)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range rs {
		out = append(out, r.Address)
	}
	return out
}

func TestDestroyRisksFromState(t *testing.T) {
	ex := Existing{Source: "state", Instances: []string{
		"aws_vpc.main", "aws_subnet.private[0]", "aws_subnet.private[1]", "aws_sqs_queue.jobs",
	}}
	dir := t.TempDir()
	writeTF(t, dir, map[string]string{
		"main.tf": `
module "network" {
  source = "./modules/network"
}
resource "aws_sqs_queue" "work" {}
moved {
  from = aws_vpc.main
  to   = module.network.aws_vpc.main
}
moved {
  from = aws_subnet.private
  to   = module.network.aws_subnet.private
}
`,
		"modules/network/main.tf": `
resource "aws_vpc" "main" {}
resource "aws_subnet" "private" {
  count = 2
}
`,
	})
	got := risksOf(t, dir, ex)
	if strings.Join(got, ",") != "aws_sqs_queue.jobs" {
		t.Fatalf("risks = %v, want only the renamed queue without a moved block", got)
	}

	// A moved block whose target the module does not declare is a risk too.
	writeTF(t, dir, map[string]string{"modules/network/main.tf": `resource "aws_vpc" "main" {}`})
	got = risksOf(t, dir, ex)
	if strings.Join(got, ",") != "aws_sqs_queue.jobs,aws_subnet.private[0],aws_subnet.private[1]" {
		t.Fatalf("risks = %v", got)
	}
}

func TestDestroyRisksCountToForEach(t *testing.T) {
	ex := Existing{Source: "state", Instances: []string{`aws_subnet.private[0]`, `aws_subnet.private[1]`}}
	dir := t.TempDir()
	writeTF(t, dir, map[string]string{"main.tf": `
resource "aws_subnet" "private" {
  for_each = toset(["a", "b"])
}
moved {
  from = aws_subnet.private[0]
  to   = aws_subnet.private["a"]
}
`})
	got := risksOf(t, dir, ex)
	if strings.Join(got, ",") != "aws_subnet.private[1]" {
		t.Fatalf("risks = %v, want the unmapped instance [1]", got)
	}
	// From sources: the switch itself is the risk without instance moves.
	src := ExistingFromSources("git", map[string][]byte{"main.tf": []byte(`resource "aws_subnet" "private" {
  count = 2
}`)})
	dir2 := t.TempDir()
	writeTF(t, dir2, map[string]string{"main.tf": `resource "aws_subnet" "private" {
  for_each = toset(["a", "b"])
}`})
	if got := risksOf(t, dir2, src); strings.Join(got, ",") != "aws_subnet.private" {
		t.Fatalf("risks from sources = %v", got)
	}
}

func TestDestroyRisksRemovedAndImplicitMoves(t *testing.T) {
	ex := Existing{Source: "state", Instances: []string{"aws_s3_bucket.logs", "aws_s3_bucket.old", "aws_iam_role.app[0]"}}
	dir := t.TempDir()
	writeTF(t, dir, map[string]string{"main.tf": `
resource "aws_s3_bucket" "logs" {
  count = 1
}
resource "aws_iam_role" "app" {}
removed {
  from = aws_s3_bucket.old
  lifecycle {
    destroy = false
  }
}
`})
	if got := risksOf(t, dir, ex); len(got) != 0 {
		t.Fatalf("implicit count moves and removed blocks are safe, got %v", got)
	}
}

func TestExistingFromState(t *testing.T) {
	p := filepath.Join(t.TempDir(), "terraform.tfstate")
	writeTF(t, filepath.Dir(p), map[string]string{"terraform.tfstate": `{"version":4,"resources":[
{"mode":"managed","type":"aws_subnet","name":"private","instances":[{"index_key":0},{"index_key":"b"}]},
{"module":"module.app","mode":"managed","type":"aws_s3_bucket","name":"uploads","instances":[{}]},
{"mode":"data","type":"aws_region","name":"current","instances":[{}]}]}`})
	ex, err := ExistingFromState(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ex.Instances, ","); got != `aws_subnet.private[0],aws_subnet.private["b"],module.app.aws_s3_bucket.uploads` {
		t.Fatalf("instances = %s", got)
	}
}

// TestRemovedWithoutKeepDestroys: a removed block without
// lifecycle { destroy = false } destroys the object (Terraform 1.13 plans
// "will be destroyed"), so it is a destroy risk, not a safe removal.
func TestRemovedWithoutKeepDestroys(t *testing.T) {
	ex := Existing{Source: "state", Instances: []string{"aws_db_instance.main"}}
	dir := t.TempDir()
	writeTF(t, dir, map[string]string{"main.tf": `
removed {
  from = aws_db_instance.main
}
`})
	got := risksOf(t, dir, ex)
	if len(got) != 1 || got[0] != "aws_db_instance.main" {
		t.Fatalf("risks = %v, want the database", got)
	}
	writeTF(t, dir, map[string]string{"main.tf": `
removed {
  from = aws_db_instance.main
  lifecycle {
    destroy = true
  }
}
`})
	if got := risksOf(t, dir, ex); len(got) != 1 {
		t.Fatalf("destroy = true: risks = %v, want the database", got)
	}
}
