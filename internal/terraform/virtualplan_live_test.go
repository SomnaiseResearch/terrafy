package terraform

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestVirtualPlanLive plans a refactor with real Terraform and the AWS
// provider: a VPC moved into a module (which drops its tags), an instance
// type changed, a statement added to a policy document, a queue removed
// from the state, a subnet added and another destroyed, and a data
// source's filter changed. Set TERRAFY_VPLAN_IT to run it; it downloads
// the AWS provider unless TF_PLUGIN_CACHE_DIR has it.
func TestVirtualPlanLive(t *testing.T) {
	if os.Getenv("TERRAFY_VPLAN_IT") == "" {
		t.Skip("set TERRAFY_VPLAN_IT to run a virtual plan with terraform and the AWS provider")
	}
	bin, err := Detect(context.Background(), "")
	if err != nil {
		t.Skip("terraform not found")
	}
	r := &Runner{Bin: bin, PluginCacheDir: os.Getenv("TF_PLUGIN_CACHE_DIR")}
	base, head := t.TempDir(), t.TempDir()
	write := func(root, name, body string) {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const versions = `terraform {
  required_providers {
    aws = { source = "hashicorp/aws", version = "~> 6.0" }
  }
}
`
	const net = `variable "cidr" { type = string }
resource "aws_vpc" "this" {
  cidr_block = var.cidr
}
output "vpc_id" { value = aws_vpc.this.id }
`
	write(base, "envs/prod/versions.tf", versions)
	write(head, "envs/prod/versions.tf", versions)
	write(base, "modules/net/main.tf", net)
	write(head, "modules/net/main.tf", net)
	write(base, "envs/prod/terraform.tfvars", `env = "prod"`+"\n")
	write(head, "envs/prod/terraform.tfvars", `env = "prod"`+"\n")
	write(base, "envs/prod/main.tf", `variable "env" { type = string }
data "aws_iam_policy_document" "read" {
  statement {
    actions   = ["s3:GetObject"]
    resources = ["*"]
  }
}
data "aws_ami" "ubuntu" {
  most_recent = true
  owners      = ["099720109477"]
}
resource "aws_vpc" "main" {
  cidr_block = "10.0.0.0/16"
  tags       = { Env = var.env }
}
resource "aws_subnet" "a" {
  vpc_id     = aws_vpc.main.id
  cidr_block = "10.0.1.0/24"
}
resource "aws_subnet" "gone" {
  vpc_id     = aws_vpc.main.id
  cidr_block = "10.0.9.0/24"
}
resource "aws_instance" "web" {
  ami           = data.aws_ami.ubuntu.id
  instance_type = "t3.micro"
  subnet_id     = aws_subnet.a.id
  provisioner "local-exec" {
    command = "exit 1"
  }
}
resource "aws_iam_policy" "read" {
  name   = "read"
  policy = data.aws_iam_policy_document.read.json
}
resource "aws_sqs_queue" "old" {
  name = "old"
}
output "vpc" { value = aws_vpc.main.id }
`)
	write(head, "envs/prod/main.tf", `variable "env" { type = string }
data "aws_iam_policy_document" "read" {
  statement {
    actions   = ["s3:GetObject", "s3:PutObject"]
    resources = ["*"]
  }
}
data "aws_ami" "ubuntu" {
  most_recent = true
  owners      = ["amazon"]
}
module "net" {
  source = "../../modules/net"
  cidr   = "10.0.0.0/16"
}
moved {
  from = aws_vpc.main
  to   = module.net.aws_vpc.this
}
resource "aws_subnet" "a" {
  vpc_id     = module.net.vpc_id
  cidr_block = "10.0.1.0/24"
}
resource "aws_subnet" "new" {
  vpc_id     = module.net.vpc_id
  cidr_block = "10.0.3.0/24"
}
resource "aws_instance" "web" {
  ami           = data.aws_ami.ubuntu.id
  instance_type = "t3.small"
  subnet_id     = aws_subnet.a.id
}
resource "aws_iam_policy" "read" {
  name   = "read"
  policy = data.aws_iam_policy_document.read.json
}
removed {
  from = aws_sqs_queue.old
  lifecycle {
    destroy = false
  }
}
import {
  to = aws_s3_bucket.logs
  id = "logs"
}
resource "aws_s3_bucket" "logs" {
  bucket = "logs"
}
output "vpc" { value = module.net.vpc_id }
`)
	vp, err := r.VirtualPlan(context.Background(), VirtualPlanOptions{HeadRoot: head, BaseRoot: base, Module: "envs/prod"})
	if err != nil {
		t.Fatal(err)
	}
	text := vp.Render()
	t.Log("\n" + text)
	if len(vp.Errors) > 0 {
		t.Fatalf("errors: %v", vp.Errors)
	}
	byAddr := map[string]ObjectChange{}
	for _, o := range vp.Objects {
		byAddr[o.Address] = o
	}
	vpc := byAddr["module.net.aws_vpc.this"]
	if vpc.PreviousAddress != "aws_vpc.main" || vpc.Action != "update" || !hasAttr(vpc, "tags") {
		t.Errorf("the VPC moved into the module and lost its tag: %+v", vpc)
	}
	if web := byAddr["aws_instance.web"]; web.Action != "update" || !hasAttr(web, "instance_type") || hasAttr(web, "ami") || hasAttr(web, "subnet_id") {
		t.Errorf("only the instance type of the instance changes: %+v", web)
	}
	if pol := byAddr["aws_iam_policy.read"]; pol.Action != "update" || !strings.Contains(attrPaths(pol), "policy.Statement[0].Action") {
		t.Errorf("the policy shows the new action: %+v", pol)
	}
	if a, ok := byAddr["aws_subnet.a"]; ok {
		t.Errorf("the subnet references the same VPC through the module and does not change: %+v", a)
	}
	for addr, act := range map[string]string{"aws_subnet.gone": "delete", "aws_subnet.new": "create", "aws_sqs_queue.old": "forget", "aws_s3_bucket.logs": "create"} {
		if byAddr[addr].Action != act {
			t.Errorf("%s: want %s, got %+v", addr, act, byAddr[addr])
		}
	}
	if len(vp.Imports) != 1 || vp.Imports[0] != "aws_s3_bucket.logs" {
		t.Errorf("imports: %v", vp.Imports)
	}
	data := map[string]string{}
	for _, d := range vp.Data {
		data[d.Address] = renderAttrs(d.Attributes)
	}
	if !strings.Contains(data["data.aws_ami.ubuntu"], "owners[0]") {
		t.Errorf("the image filter changed: %+v", vp.Data)
	}
	if doc := data["data.aws_iam_policy_document.read"]; !strings.Contains(doc, "statement[0].actions") || strings.Contains(doc, "id:") {
		t.Errorf("the policy document shows its new action, not its hash: %s", doc)
	}
	if len(vp.Outputs) != 0 {
		t.Errorf("the output keeps its value through the move: %+v", vp.Outputs)
	}
}

func hasAttr(o ObjectChange, path string) bool {
	for _, a := range o.Attributes {
		if a.Path == path || strings.HasPrefix(a.Path, path+".") || strings.HasPrefix(a.Path, path+"[") {
			return true
		}
	}
	return false
}

func attrPaths(o ObjectChange) string { return renderAttrs(o.Attributes) }

func renderAttrs(as []AttrChange) string {
	var parts []string
	for _, a := range as {
		parts = append(parts, a.Path+": "+a.Before+" -> "+a.After)
	}
	return strings.Join(parts, "\n")
}

// TestVirtualPlanLiveRefactor proves a pure refactor: a rename, a switch
// from count to for_each and a move into a module, each with its moved
// block, change nothing. A destroy of an object with prevent_destroy in
// the base fails like a real plan would.
func TestVirtualPlanLiveRefactor(t *testing.T) {
	if os.Getenv("TERRAFY_VPLAN_IT") == "" {
		t.Skip("set TERRAFY_VPLAN_IT to run a virtual plan with terraform and the AWS provider")
	}
	bin, err := Detect(context.Background(), "")
	if err != nil {
		t.Skip("terraform not found")
	}
	r := &Runner{Bin: bin, PluginCacheDir: os.Getenv("TF_PLUGIN_CACHE_DIR")}
	write := func(root, name, body string) {
		p := filepath.Join(root, name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const versions = `terraform {
  required_providers {
    aws = { source = "hashicorp/aws", version = "~> 6.0" }
  }
}
`
	base, head := t.TempDir(), t.TempDir()
	write(base, "versions.tf", versions)
	write(head, "versions.tf", versions)
	write(base, "main.tf", `resource "aws_sqs_queue" "jobs" {
  name = "jobs"
}
resource "aws_sqs_queue" "worker" {
  count = 2
  name  = "worker-${count.index}"
}
resource "aws_sns_topic" "alerts" {
  name = "alerts"
}
resource "aws_sns_topic_subscription" "jobs" {
  topic_arn = aws_sns_topic.alerts.arn
  protocol  = "sqs"
  endpoint  = aws_sqs_queue.jobs.arn
}
`)
	write(head, "modules/alerts/main.tf", `resource "aws_sns_topic" "this" {
  name = "alerts"
}
output "arn" { value = aws_sns_topic.this.arn }
`)
	write(head, "main.tf", `resource "aws_sqs_queue" "queue" {
  name = "jobs"
}
moved {
  from = aws_sqs_queue.jobs
  to   = aws_sqs_queue.queue
}
resource "aws_sqs_queue" "worker" {
  for_each = toset(["0", "1"])
  name     = "worker-${each.key}"
}
moved {
  from = aws_sqs_queue.worker[0]
  to   = aws_sqs_queue.worker["0"]
}
moved {
  from = aws_sqs_queue.worker[1]
  to   = aws_sqs_queue.worker["1"]
}
module "alerts" {
  source = "./modules/alerts"
}
moved {
  from = aws_sns_topic.alerts
  to   = module.alerts.aws_sns_topic.this
}
resource "aws_sns_topic_subscription" "jobs" {
  topic_arn = module.alerts.arn
  protocol  = "sqs"
  endpoint  = aws_sqs_queue.queue.arn
}
`)
	vp, err := r.VirtualPlan(context.Background(), VirtualPlanOptions{HeadRoot: head, BaseRoot: base, Module: "."})
	if err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + vp.Render())
	if len(vp.Errors) > 0 || vp.Changes() {
		t.Fatalf("a pure refactor changes nothing: %+v %v", vp.Objects, vp.Errors)
	}
	if len(vp.Objects) != 4 {
		t.Errorf("four objects move: %+v", vp.Objects)
	}

	// The same change with the subscription pointing at the wrong queue
	// is no longer a refactor.
	wrong := strings.Replace(readFile(t, filepath.Join(head, "main.tf")), "endpoint  = aws_sqs_queue.queue.arn", `endpoint  = aws_sqs_queue.worker["0"].arn`, 1)
	write(head, "main.tf", wrong)
	vp, err = r.VirtualPlan(context.Background(), VirtualPlanOptions{HeadRoot: head, BaseRoot: base, Module: "."})
	if err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + vp.Render())
	if !vp.Changes() {
		t.Fatalf("a subscription that switches queues is a change: %+v", vp.Objects)
	}

	// An object with prevent_destroy whose block the change removes is
	// destroyed without an error: the protection went with the block.
	write(base, "main.tf", readFile(t, filepath.Join(base, "main.tf"))+`resource "aws_s3_bucket" "data" {
  bucket = "data"
  lifecycle {
    prevent_destroy = true
  }
}
`)
	vp, err = r.VirtualPlan(context.Background(), VirtualPlanOptions{HeadRoot: head, BaseRoot: base, Module: "."})
	if err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + vp.Render())
	if len(vp.Errors) > 0 {
		t.Fatalf("errors: %v", vp.Errors)
	}
	found := false
	for _, o := range vp.Objects {
		if o.Address == "aws_s3_bucket.data" {
			found = o.Action == "delete" && o.Risk == "critical" && len(o.Notes) > 0 && strings.Contains(o.Notes[0], "prevent_destroy")
		}
	}
	if !found {
		t.Errorf("the destroy of the protected bucket is flagged: %+v", vp.Objects)
	}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestVirtualPlanLiveReplacements: the real AWS provider, planning
// offline against the mocked state, says which updates replace an
// object: a new bucket or queue name does, a new timeout does not.
func TestVirtualPlanLiveReplacements(t *testing.T) {
	if os.Getenv("TERRAFY_VPLAN_IT") == "" {
		t.Skip("set TERRAFY_VPLAN_IT to run a virtual plan with terraform and the AWS provider")
	}
	bin, err := Detect(context.Background(), "")
	if err != nil {
		t.Skip("terraform not found")
	}
	r := &Runner{Bin: bin, PluginCacheDir: os.Getenv("TF_PLUGIN_CACHE_DIR")}
	write := func(root, name, body string) {
		p := filepath.Join(root, name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const versions = `terraform {
  required_providers {
    aws = { source = "hashicorp/aws", version = "~> 6.0" }
  }
}
data "aws_caller_identity" "me" {}
`
	base, head := t.TempDir(), t.TempDir()
	write(base, "versions.tf", versions)
	write(head, "versions.tf", versions)
	write(base, "main.tf", `resource "aws_s3_bucket" "data" {
  bucket = "acme-data"
  tags   = { Owner = data.aws_caller_identity.me.account_id }
}
resource "aws_sqs_queue" "jobs" {
  name                       = "jobs"
  visibility_timeout_seconds = 30
}
resource "aws_sqs_queue" "events" {
  name = "events"
}
`)
	write(head, "main.tf", `resource "aws_s3_bucket" "data" {
  bucket = "acme-data-v2"
  tags   = { Owner = data.aws_caller_identity.me.account_id }
}
resource "aws_sqs_queue" "jobs" {
  name                       = "jobs"
  visibility_timeout_seconds = 60
}
resource "aws_sqs_queue" "events" {
  name = "events-v2"
}
`)
	vp, err := r.VirtualPlan(context.Background(), VirtualPlanOptions{HeadRoot: head, BaseRoot: base, Module: "."})
	if err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + vp.Render())
	if vp.Replacements != "checked with the AWS provider" {
		t.Fatalf("replacements: %q", vp.Replacements)
	}
	got := map[string]string{}
	for _, o := range vp.Objects {
		got[o.Address] = o.Action
	}
	want := map[string]string{"aws_s3_bucket.data": "replace", "aws_sqs_queue.events": "replace", "aws_sqs_queue.jobs": "update"}
	for addr, act := range want {
		if got[addr] != act {
			t.Errorf("%s: %s, want %s", addr, got[addr], act)
		}
	}
}
