package terraform

import (
	"path/filepath"
	"testing"
)

func TestLocate(t *testing.T) {
	root := t.TempDir()
	writeEnvFiles(t, root, map[string]string{
		"main.tf": `resource "aws_s3_bucket" "logs" {}

data "aws_ami" "ubuntu" {}

module "net" {
  source = "./modules/net"
}
`,
		"modules/net/main.tf": `resource "aws_subnet" "a" {}

module "vpc" {
  source  = "terraform-aws-modules/vpc/aws"
  version = "5.21.0"
}
`,
	})
	ws, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	for addr, want := range map[string]string{
		"aws_s3_bucket.logs":                    "main.tf:1",
		"data.aws_ami.ubuntu":                   "main.tf:3",
		"module.net.aws_subnet.a[0]":            "modules/net/main.tf:1",
		`module.net["a.b"].aws_subnet.a["x.y"]`: "modules/net/main.tf:1",
		"module.net.module.vpc.aws_vpc.this[0]": "module net.vpc (terraform-aws-modules/vpc/aws 5.21.0), called at modules/net/main.tf:3",
		`module.net[0].module.vpc.aws_subnet.b`: "module net.vpc (terraform-aws-modules/vpc/aws 5.21.0), called at modules/net/main.tf:3",
	} {
		loc, ok := Locate(ws, filepath.Clean(root), addr)
		if !ok || loc.String() != want {
			t.Errorf("%s: %q (%v), want %q", addr, loc.String(), ok, want)
		}
	}
	for _, addr := range []string{"aws_s3_bucket.other", "module.gone.aws_x.y", "module.net.aws_subnet.b", "data.aws_ami.other"} {
		if loc, ok := Locate(ws, filepath.Clean(root), addr); ok {
			t.Errorf("%s located at %s", addr, loc)
		}
	}
}

func TestAddressSteps(t *testing.T) {
	got := addressSteps(`module.a["x.y\"]z"].module.b[0].aws_x.y["k.v"]`)
	want := []string{"module", "a", "module", "b", "aws_x", "y"}
	if len(got) != len(want) {
		t.Fatalf("got %q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %q", got)
		}
	}
}
