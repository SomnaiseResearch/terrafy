package split

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeModule writes files into a new root module directory named name
// below a temporary project and returns its path and the project.
func writeModule(t *testing.T, name string, files map[string]string) (string, string) {
	t.Helper()
	project := t.TempDir()
	dir := filepath.Join(project, name)
	for rel, body := range files {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir, project
}

// TestSplitReviewFindings covers what a review of the split found:
// providers that read variables, non-literal indexes across the cut,
// depends_on entries, outputs that read variables, import blocks and
// local module sources.
func TestSplitReviewFindings(t *testing.T) {
	dir, project := writeModule(t, "prod", map[string]string{
		"main.tf": `variable "region" {
  type = string
}

variable "env" {
  type = string
}

provider "aws" {
  region = var.region
}

resource "aws_vpc" "main" {
  cidr_block = "10.0.0.0/16"
}

resource "aws_subnet" "private" {
  count      = 2
  vpc_id     = aws_vpc.main.id
  cidr_block = cidrsubnet("10.0.0.0/16", 8, count.index)
}

resource "aws_route_table_association" "private" {
  count     = 2
  subnet_id = aws_subnet.private[count.index].id
}

resource "aws_instance" "app" {
  ami           = "ami-1"
  instance_type = "t3.micro"
  depends_on    = [aws_vpc.main, aws_route_table_association.private]
}

module "flow_logs" {
  source = "../modules/flow-logs"
  vpc_id = aws_vpc.main.id
}

import {
  to = aws_vpc.main
  id = "vpc-123"
}

output "vpc_name" {
  value = "${var.env}-${aws_vpc.main.id}"
}
`,
	})
	if err := os.MkdirAll(filepath.Join(project, "modules", "flow-logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	to := filepath.Join(project, "stacks", "network")
	p, err := Analyze(Options{Dir: dir, Move: []string{"aws_vpc.main", "aws_subnet.private", "module.flow_logs"}, To: to})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Problems) > 0 {
		t.Fatalf("problems: %v", p.Problems)
	}
	if strings.Join(p.Copied, ",") != "var.env,var.region" {
		t.Errorf("the provider's and the moved output's variables come along: %v", p.Copied)
	}
	if len(p.Links) != 1 || p.Links[0].Ref != "aws_subnet.private.id" {
		t.Fatalf("links %+v", p.Links)
	}
	oldMain := string(p.Files[filepath.Join(dir, "main.tf")])
	if !strings.Contains(oldMain, "subnet_id = data.terraform_remote_state.network.outputs.aws_subnet_private_id[count.index]") {
		t.Errorf("the index survives the rewrite:\n%s", oldMain)
	}
	if !strings.Contains(oldMain, "depends_on    = [aws_route_table_association.private]") {
		t.Errorf("the dependency on the moved VPC is dropped, the other kept:\n%s", oldMain)
	}
	if strings.Contains(oldMain, "import {") {
		t.Errorf("the import of the moved VPC stayed in the old root:\n%s", oldMain)
	}
	newMain := string(p.Files[filepath.Join(to, "main.tf")])
	if !strings.Contains(newMain, `source = "../../modules/flow-logs"`) {
		t.Errorf("the module source points at the same directory from the new root:\n%s", newMain)
	}
	imports := string(p.Files[filepath.Join(to, "imports.tf")])
	if !strings.Contains(imports, `id = "vpc-123"`) {
		t.Errorf("the import block came along:\n%s", imports)
	}
	if !strings.Contains(string(p.Files[filepath.Join(to, "variables.tf")]), `variable "region"`) {
		t.Error("variable region is missing in the new root")
	}
}

// TestSplitRefusesSameKeyAndPartialBackends: a new root whose state key
// would be the old one's, or a backend whose key comes from elsewhere,
// would make the new root plan against the old state.
func TestSplitRefusesSameKeyAndPartialBackends(t *testing.T) {
	src := func(backend string) map[string]string {
		return map[string]string{"main.tf": "terraform {\n" + backend + "}\n\nresource \"aws_sqs_queue\" \"q\" {\n  name = \"q\"\n}\n\nresource \"aws_sns_topic\" \"t\" {\n  name = \"t\"\n}\n"}
	}
	dir, project := writeModule(t, "prod", src("  backend \"s3\" {\n    bucket = \"b\"\n    key    = \"prod/terraform.tfstate\"\n  }\n"))
	p, err := Analyze(Options{Dir: dir, Move: []string{"aws_sqs_queue.q"}, To: filepath.Join(project, "other", "prod")})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Problems) != 1 || !strings.Contains(p.Problems[0], "the old root's own") {
		t.Errorf("same key: %v", p.Problems)
	}
	dir, project = writeModule(t, "prod", src("  backend \"s3\" {\n    bucket = \"b\"\n  }\n"))
	p, err = Analyze(Options{Dir: dir, Move: []string{"aws_sqs_queue.q"}, To: filepath.Join(project, "messaging")})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Problems) != 1 || !strings.Contains(p.Problems[0], "partial configuration") {
		t.Errorf("partial backend: %v", p.Problems)
	}
}

// TestSplitProblemsForProvidersAndTriggers: a provider configured from an
// object, and replace_triggered_by across the cut, cannot work.
func TestSplitProblemsForProvidersAndTriggers(t *testing.T) {
	dir, project := writeModule(t, "prod", map[string]string{"main.tf": `resource "aws_eks_cluster" "main" {
  name     = "main"
  role_arn = "arn:aws:iam::123456789012:role/eks"
  vpc_config {
    subnet_ids = ["subnet-1"]
  }
}

provider "kubernetes" {
  host = aws_eks_cluster.main.endpoint
}

resource "aws_sqs_queue" "q" {
  name = "q"
  lifecycle {
    replace_triggered_by = [aws_eks_cluster.main.id]
  }
}
`})
	p, err := Analyze(Options{Dir: dir, Move: []string{"aws_eks_cluster.main"}, To: filepath.Join(project, "cluster")})
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(p.Problems, "\n")
	if !strings.Contains(text, "kubernetes provider block reads aws_eks_cluster.main") || !strings.Contains(text, "replace_triggered_by") {
		t.Errorf("problems:\n%s", text)
	}
}

func TestOtherStateReads(t *testing.T) {
	dir := t.TempDir()
	src := "data \"terraform_remote_state\" \"network\" {\n  backend = \"local\"\n}\n\ndata \"terraform_remote_state\" \"dns\" {\n  backend = \"gcs\"\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := otherStateReads(dir, map[string]bool{"network": true}); len(got) != 1 || got[0] != "data.terraform_remote_state.dns" {
		t.Errorf("got %v", got)
	}
}

func TestLiteralQuotesKeys(t *testing.T) {
	got := literal(map[string]any{"kubernetes.io/role/elb": "1", "Name": "x"})
	if got != `{ "Name" = "x", "kubernetes.io/role/elb" = "1" }` {
		t.Errorf("literal = %s", got)
	}
}
