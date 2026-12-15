package tftools

import (
	"os"
	"path/filepath"
	"testing"
)

// TestOneMockIsNotAll: a test file that mocks aws but not google still
// applies against real Google Cloud.
func TestOneMockIsNotAll(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("main.tf", `resource "aws_s3_bucket" "b" {}
resource "google_storage_bucket" "g" {}
resource "random_id" "r" {}
`)
	write("a.tftest.hcl", `mock_provider "aws" {}
run "x" {}
`)
	if applies, _ := testSafety(dir); !applies {
		t.Error("the unmocked google provider was not seen")
	}
	write("a.tftest.hcl", `mock_provider "aws" {}
mock_provider "google" {}
run "x" {}
`)
	if applies, reasons := testSafety(dir); applies {
		t.Errorf("every cloud provider is mocked, random needs no account: %v", reasons)
	}
}
