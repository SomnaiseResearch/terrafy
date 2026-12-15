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
	test, err := mockTest(m)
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
