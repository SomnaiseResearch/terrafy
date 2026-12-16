package terraform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMockDefaultsForFormatSensitiveReferences(t *testing.T) {
	dir := t.TempDir()
	src := `
data "aws_vpc" "default" {
  default = true
}

resource "aws_iam_role" "r" {
  name               = "x"
  assume_role_policy = "{}"
}

resource "aws_vpc_security_group_egress_rule" "dns" {
  security_group_id = "sg-1"
  cidr_ipv4         = data.aws_vpc.default.cidr_block
  ip_protocol       = "udp"
}

resource "aws_lambda_function" "f" {
  function_name = "f"
  role          = aws_iam_role.r.arn
  description   = aws_iam_role.r.name
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := ScanModule(dir)
	if err != nil {
		t.Fatal(err)
	}
	test, err := mockTest(m, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"mock_data \"aws_vpc\" {\n    defaults = {\n      cidr_block = \"10.0.0.0/16\"",
		"mock_resource \"aws_iam_role\" {\n    defaults = {\n      arn = \"arn:aws:iam::123456789012:role/terrafy-mock\"",
	} {
		if !strings.Contains(test, want) {
			t.Errorf("missing %q in:\n%s", want, test)
		}
	}
	if strings.Contains(test, "name =") {
		t.Errorf("a plain name got a default:\n%s", test)
	}
}

func TestMockFormatValues(t *testing.T) {
	for _, c := range []struct{ typ, attr, want string }{
		{"aws_iam_policy_document", "json", `"{\"Version\":\"2012-10-17\",\"Statement\":[]}"`},
		{"aws_availability_zones", "names", `["us-east-1a", "us-east-1b", "us-east-1c"]`},
		{"aws_subnets", "ids", `["mock-0123456789abcdef0", "mock-0123456789abcdef1"]`},
		{"aws_partition", "partition", `"aws"`},
		{"aws_region", "name", `"us-east-1"`},
		{"azurerm_client_config", "tenant_id", `"00000000-0000-0000-0000-000000000000"`},
		{"tls_private_key", "public_key_openssh", `"` + mockSSHKey + `"`},
		{"google_compute_network", "id", `"projects/mock-project-123456/global/networks/mock"`},
		{"aws_s3_bucket", "bucket", ""},
	} {
		if got := mockFormatValue(c.typ, c.attr); got != c.want {
			t.Errorf("%s.%s = %s, want %s", c.typ, c.attr, got, c.want)
		}
	}
}
