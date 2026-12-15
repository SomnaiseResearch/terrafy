package terraform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestExplainPlan: each change is attributed to what caused it, through
// locals to the changed variable, and what nothing explains comes first.
func TestExplainPlan(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"variables.tf": "variable \"size\" {\n  type    = string\n  default = \"t3.small\"\n}\n\nvariable \"name\" {\n  type = string\n}\n",
		"main.tf": `locals {
  instance_type = var.size
  label         = "web"
}

resource "aws_instance" "app" {
  count         = 2
  instance_type = local.instance_type
}

resource "aws_s3_bucket" "logs" {
  bucket = "logs"
}

resource "aws_iam_role" "ci" {
  name = var.name
}

module "net" {
  source = "./modules/net"
}
`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a := &Analysis{Changes: []Change{
		{Address: "aws_instance.app[0]", Action: "update"},
		{Address: "aws_instance.app[1]", Action: "update"},
		{Address: "aws_s3_bucket.logs", Action: "update"},
		{Address: "aws_iam_role.ci", Action: "update"},
		{Address: "module.net.aws_vpc.this", Action: "create"},
		{Address: "aws_s3_bucket.new", PreviousAddress: "aws_s3_bucket.old", Action: "no-op"},
		{Address: "aws_sns_topic.moved", PreviousAddress: "aws_sns_topic.old", Action: "update"},
	}}
	changed := map[string]map[int]bool{"variables.tf": {3: true}, "main.tf": {12: true}}
	causes := ExplainPlan(a, dir, changed, map[string]bool{"net": true})
	var got []string
	for _, c := range causes {
		var addrs []string
		for _, ch := range c.Changes {
			addrs = append(addrs, ch.Address)
		}
		got = append(got, c.Why+": "+strings.Join(addrs, ","))
	}
	want := []string{
		": aws_iam_role.ci",
		"`local.instance_type` changed: aws_instance.app[0],aws_instance.app[1]",
		"`aws_s3_bucket.logs` changed (main.tf:11): aws_s3_bucket.logs",
		"module `net`: its source changed: module.net.aws_vpc.this",
		"moved blocks: aws_sns_topic.moved",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("causes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
