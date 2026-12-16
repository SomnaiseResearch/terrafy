package terraform

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// TestReadersOf: root modules that read another's state through
// terraform_remote_state or tfe_outputs are found with the outputs they
// read; settings that are not literal or point elsewhere are not.
func TestReadersOf(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"network/main.tf": `terraform {
  backend "s3" {
    bucket = "acme-state"
    key    = "network/terraform.tfstate"
    region = "eu-central-1"
  }
}
output "vpc_id" { value = "x" }
`,
		"app/main.tf": `data "terraform_remote_state" "net" {
  backend = "s3"
  config = {
    bucket = "acme-state"
    key    = "network/terraform.tfstate"
    region = "eu-central-1"
  }
}
data "terraform_remote_state" "other" {
  backend = "s3"
  config = {
    bucket = "acme-state"
    key    = "dns/terraform.tfstate"
  }
}
data "terraform_remote_state" "dynamic" {
  backend = "s3"
  config = {
    bucket = var.bucket
    key    = "network/terraform.tfstate"
  }
}
variable "bucket" { type = string }
resource "aws_instance" "web" {
  subnet_id = data.terraform_remote_state.net.outputs.private_subnets[0]
  tags      = { vpc = data.terraform_remote_state.net.outputs.vpc_id }
}
`,
		"platform/main.tf": `terraform {
  cloud {
    organization = "acme"
    workspaces {
      name = "platform"
    }
  }
}
output "cluster" { value = "c" }
`,
		"svc/main.tf": `data "tfe_outputs" "platform" {
  organization = "acme"
  workspace    = "platform"
}
resource "aws_ssm_parameter" "p" {
  name  = "cluster"
  value = data.tfe_outputs.platform.nonsensitive_values.cluster
}
`,
		"local/main.tf": `output "name" { value = "n" }
`,
		"reader/main.tf": `data "terraform_remote_state" "l" {
  backend = "local"
  config = {
    path = "../local/terraform.tfstate"
  }
}
output "copy" { value = data.terraform_remote_state.l.outputs["name"] }
`,
	}
	for name, body := range files {
		p := filepath.Join(root, name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	readers := ws.ReadersOf(filepath.Join(root, "network"))
	if len(readers) != 1 || readers[0].Address != "data.terraform_remote_state.net" || !reflect.DeepEqual(readers[0].Outputs, []string{"private_subnets", "vpc_id"}) {
		t.Errorf("network: %+v", readers)
	}
	if ref, ok := BackendRef(ws.Find(filepath.Join(root, "network"))); !ok || ref != "s3://acme-state/network/terraform.tfstate" {
		t.Errorf("network ref %q %v", ref, ok)
	}
	readers = ws.ReadersOf(filepath.Join(root, "platform"))
	if len(readers) != 1 || readers[0].Address != "data.tfe_outputs.platform" || !reflect.DeepEqual(readers[0].Outputs, []string{"cluster"}) {
		t.Errorf("platform: %+v", readers)
	}
	readers = ws.ReadersOf(filepath.Join(root, "local"))
	if len(readers) != 1 || readers[0].Address != "data.terraform_remote_state.l" || !reflect.DeepEqual(readers[0].Outputs, []string{"name"}) {
		t.Errorf("local: %+v", readers)
	}
	if r := ws.ReadersOf(filepath.Join(root, "app")); len(r) != 0 {
		t.Errorf("nobody reads app: %+v", r)
	}
}
