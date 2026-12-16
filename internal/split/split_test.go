package split

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const mainTF = `terraform {
  required_providers {
    aws = { source = "hashicorp/aws", version = "~> 6.0" }
  }
  backend "s3" {
    bucket = "acme-state"
    key    = "prod/terraform.tfstate"
    region = "eu-central-1"
  }
}

provider "aws" {
  region = "eu-central-1"
}

variable "env" {
  type = string
}

locals {
  name = "acme-${var.env}"
}

data "aws_availability_zones" "all" {}

resource "aws_vpc" "main" {
  cidr_block = "10.0.0.0/16"
  tags       = { Name = local.name }
}

resource "aws_subnet" "private" {
  count             = 2
  vpc_id            = aws_vpc.main.id
  cidr_block        = cidrsubnet(aws_vpc.main.cidr_block, 8, count.index)
  availability_zone = data.aws_availability_zones.all.names[count.index]
}

resource "aws_instance" "app" {
  ami           = "ami-123"
  instance_type = "t3.micro"
  subnet_id     = aws_subnet.private[0].id
  tags          = { Name = local.name }
}

output "vpc_id" {
  value = aws_vpc.main.id
}

output "app_ip" {
  value = aws_instance.app.private_ip
}
`

const stateJSON = `{
  "version": 4, "terraform_version": "1.13.1", "serial": 7, "lineage": "abc",
  "outputs": {"vpc_id": {"value": "vpc-1", "type": "string"}, "app_ip": {"value": "10.0.0.5", "type": "string"}},
  "resources": [
    {"mode": "managed", "type": "aws_vpc", "name": "main", "provider": "provider[\"registry.terraform.io/hashicorp/aws\"]",
     "instances": [{"schema_version": 1, "attributes": {"id": "vpc-1"}, "identity": {"account_id": "123456789012", "id": "vpc-1", "region": "eu-central-1"}}]},
    {"mode": "managed", "type": "aws_subnet", "name": "private", "provider": "provider[\"registry.terraform.io/hashicorp/aws\"]",
     "instances": [{"index_key": 0, "attributes": {"id": "subnet-1"}}, {"index_key": 1, "attributes": {"id": "subnet-2"}}]},
    {"mode": "managed", "type": "aws_instance", "name": "app", "provider": "provider[\"registry.terraform.io/hashicorp/aws\"]",
     "instances": [{"attributes": {"id": "i-1"}}]},
    {"mode": "data", "type": "aws_availability_zones", "name": "all", "provider": "provider[\"registry.terraform.io/hashicorp/aws\"]",
     "instances": [{"attributes": {"id": "eu-central-1"}}]}
  ]
}`

func setup(t *testing.T) (dir, to string) {
	root := t.TempDir()
	dir = filepath.Join(root, "prod")
	to = filepath.Join(root, "network")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"main.tf": mainTF, "terraform.tfstate": stateJSON, "terraform.tfvars": "env = \"prod\"\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir, to
}

// TestAnalyzeSplit moves the network out of a root module: the VPC and
// its subnets move with the data source, local and variable they use, the
// instance reads its subnet from the new state, the output that only
// reads the VPC moves along, and the state's instances become imports
// (by identity where the provider recorded one).
func TestAnalyzeSplit(t *testing.T) {
	dir, to := setup(t)
	p, err := Analyze(Options{Dir: dir, Move: []string{"aws_vpc.main", "aws_subnet.*"}, To: to})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Problems) > 0 {
		t.Fatalf("problems: %v", p.Problems)
	}
	if strings.Join(p.Moved, ",") != "aws_subnet.private,aws_vpc.main" {
		t.Errorf("moved %v", p.Moved)
	}
	if strings.Join(p.Copied, ",") != "data.aws_availability_zones.all,local.name,var.env" {
		t.Errorf("copied %v", p.Copied)
	}
	if len(p.Links) != 1 || !p.Links[0].ToNew || p.Links[0].Ref != "aws_subnet.private.id" || p.Links[0].Output != "aws_subnet_private_id" || p.Links[0].By[0] != "aws_instance.app" {
		t.Errorf("links %+v", p.Links)
	}
	if strings.Join(p.MovedOutputs, ",") != "output.vpc_id" {
		t.Errorf("moved outputs %v", p.MovedOutputs)
	}
	if len(p.Imports) != 3 || p.Imports[2].To != "aws_vpc.main" || p.Imports[2].Identity["id"] != "vpc-1" || p.Imports[0].To != "aws_subnet.private[0]" || p.Imports[0].ID != "subnet-1" {
		t.Errorf("imports %+v", p.Imports)
	}
	file := func(path string) string {
		data, ok := p.Files[path]
		if !ok {
			t.Fatalf("no file %s; have %v", path, keys(p.Files))
		}
		return string(data)
	}
	oldMain := file(filepath.Join(dir, "main.tf"))
	for _, gone := range []string{`resource "aws_vpc"`, `resource "aws_subnet"`, `output "vpc_id"`} {
		if strings.Contains(oldMain, gone) {
			t.Errorf("%s stayed in the old root:\n%s", gone, oldMain)
		}
	}
	if !strings.Contains(oldMain, "subnet_id     = data.terraform_remote_state.network.outputs.aws_subnet_private_id[0]") {
		t.Errorf("the instance does not read the new state:\n%s", oldMain)
	}
	extra := file(filepath.Join(dir, "split_network.tf"))
	for _, want := range []string{"removed {\n  from = aws_subnet.private", "removed {\n  from = aws_vpc.main", "destroy = false",
		`data "terraform_remote_state" "network"`, `key    = "network/terraform.tfstate"`, `bucket = "acme-state"`} {
		if !strings.Contains(extra, want) {
			t.Errorf("missing %q in the old root's split file:\n%s", want, extra)
		}
	}
	newMain := file(filepath.Join(to, "main.tf"))
	for _, want := range []string{`resource "aws_vpc" "main"`, `resource "aws_subnet" "private"`, `data "aws_availability_zones" "all"`, `name = "acme-${var.env}"`} {
		if !strings.Contains(newMain, want) {
			t.Errorf("missing %q in the new root:\n%s", want, newMain)
		}
	}
	versions := file(filepath.Join(to, "versions.tf"))
	if !strings.Contains(versions, `key    = "network/terraform.tfstate"`) || !strings.Contains(versions, "required_providers") {
		t.Errorf("versions:\n%s", versions)
	}
	outputs := file(filepath.Join(to, "outputs.tf"))
	if !strings.Contains(outputs, `output "vpc_id"`) || !strings.Contains(outputs, "value = aws_subnet.private[*].id") {
		t.Errorf("outputs:\n%s", outputs)
	}
	imports := file(filepath.Join(to, "imports.tf"))
	if !strings.Contains(imports, "to = aws_vpc.main\n  identity = {\n    account_id = \"123456789012\"") || !strings.Contains(imports, "to = aws_subnet.private[1]\n  id = \"subnet-2\"") {
		t.Errorf("imports:\n%s", imports)
	}
	if !strings.Contains(file(filepath.Join(to, "variables.tf")), `variable "env"`) || !strings.Contains(file(filepath.Join(to, "terraform.tfvars")), `env = "prod"`) {
		t.Error("the variable and its value did not come along")
	}
	if !strings.Contains(file(filepath.Join(to, "providers.tf")), `provider "aws"`) {
		t.Error("no provider in the new root")
	}
}

// TestAnalyzeSplitRefusesCycles: when what stays reads what moves and the
// other way round, the two states could never be applied in order.
func TestAnalyzeSplitRefusesCycles(t *testing.T) {
	dir, to := setup(t)
	p, err := Analyze(Options{Dir: dir, Move: []string{"aws_subnet.private"}, To: to})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Problems) != 1 || !strings.Contains(p.Problems[0], "each state would read the other") {
		t.Fatalf("problems %v", p.Problems)
	}
	if len(p.Files) != 0 {
		t.Error("files were rendered for a split that cannot work")
	}
}

func TestStateKeyFor(t *testing.T) {
	for _, c := range []struct{ key, want string }{
		{"prod/terraform.tfstate", "network/terraform.tfstate"},
		{"envs/prod/app.tfstate", "envs/network/app.tfstate"},
		{"terraform.tfstate", "network/terraform.tfstate"},
		{"a/b.tfstate", "a/network/b.tfstate"},
	} {
		if got := stateKeyFor(c.key, "/x/prod", "/x/network"); got != c.want {
			t.Errorf("stateKeyFor(%q) = %q, want %q", c.key, got, c.want)
		}
	}
}

func keys(m map[string][]byte) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
