package terraform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCacheHolds(t *testing.T) {
	cache := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cache, "registry.terraform.io", "hashicorp", "aws", "6.75.0", "darwin_arm64"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := &Runner{PluginCacheDir: cache}
	dir := t.TempDir()
	write := func(src string) {
		if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(`resource "aws_sqs_queue" "q" {}`)
	if !r.cacheHolds(dir) {
		t.Error("aws is cached, but cacheHolds says no")
	}
	write(`resource "aws_sqs_queue" "q" {}
resource "random_id" "x" {
  byte_length = 4
}`)
	if r.cacheHolds(dir) {
		t.Error("random is not cached: pre-locking would download it twice")
	}
}
