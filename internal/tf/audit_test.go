package tf

import (
	"github.com/SomnaiseResearch/terra/internal/project"
	"strings"
	"testing"
)

func TestRules(t *testing.T) {
	for _, test := range []struct{ code, src string }{
		{"AWS01", `resource "aws_security_group" "edge" {
 ingress {
 from_port = 20
 to_port = 25
 protocol = "tcp"
 ipv6_cidr_blocks = ["::/0"]
 }
}`},
		{"AWS03", `resource "aws_iam_policy" "all" {
 policy = jsonencode({Statement=[{Effect="Allow", Action=["*"], Resource="*"}]})
}`},
		{"GCP02", `resource "google_project_iam_member" "pub" { member="allUsers" }`},
		{"AZ01", `resource "azurerm_storage_container" "bad" { container_access_type="blob" }`},
		{"SEC01", `variable "db_password" { default="fake_test_password" }`},
		{"TF001", `this {`},
		{"TF103", `module "net" { source="org/vpc/aws" }`},
		{"", `resource "aws_db_instance" "ok" { password=var.password }`},
		{"", `resource "aws_iam_policy" "deny" {
 policy=jsonencode({Statement={Effect="Deny",Action="*",Resource="*"}})
}`},
		{"", `resource "aws_security_group" "out" {
 egress { cidr_blocks = ["0.0.0.0/0"] }
}`},
	} {
		got := Analyze("main.tf", []byte(test.src))
		found := false
		for _, f := range got {
			if f.Rule == test.code {
				found = true
			}
			if strings.Contains(f.String(), "fake_test_password") {
				t.Fatal("secret leaked")
			}
		}
		if test.code == "" && len(got) > 0 || test.code != "" && !found {
			t.Errorf("%s: %+v", test.code, got)
		}
	}
}
func TestInspect(t *testing.T) {
	p, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Root.Close()
	for file, content := range map[string]string{
		".terraform.lock.hcl": `provider "registry.terraform.io/hashicorp/aws" { version = "5.100.0" }`,
		"versions.tf": `terraform {
 required_providers {
  east = { source = "hashicorp/aws", version = "~> 5.0" }
 }
}`,
		"main.tf": `resource "aws_vpc" "this" { cidr_block=var.network }
output "id" { value=aws_vpc.this.id }`,
		"outputs.tf": `output "id" { value="another" }`,
	} {
		if err := p.Root.WriteFile(file, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	index, fs, err := Inspect(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"locked hashicorp/aws 5.100.0", "east=hashicorp/aws ~> 5.0", "aws_vpc.this → var.network", "output.id → aws_vpc.this.id"} {
		if !strings.Contains(index, part) {
			t.Error(index)
		}
	}
	for _, f := range fs {
		if f.Rule == "TF002" {
			return
		}
	}
	t.Fatal("duplicate not detected")
}
func TestRedact(t *testing.T) {
	for _, s := range []string{`password = "mysecret"`, `"access_token": "mysecret"`, `secret_key=mysecret`} {
		if strings.Contains(Redact(s), "mysecret") {
			t.Fatal(s)
		}
	}
}
