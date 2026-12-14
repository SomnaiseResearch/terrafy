package graph

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildAndRender(t *testing.T) {
	dir := t.TempDir()
	src := `
resource "aws_kms_key" "k" {}
resource "aws_s3_bucket" "b" {}
resource "aws_s3_bucket_server_side_encryption_configuration" "b" {
  bucket = aws_s3_bucket.b.id
  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm     = "aws:kms"
      kms_master_key_id = aws_kms_key.k.arn
    }
  }
}
module "net" {
  source = "./modules/net"
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	g, err := Build(dir)
	if err != nil {
		t.Fatal(err)
	}
	enc := g.Nodes["aws_s3_bucket_server_side_encryption_configuration.b"]
	if enc == nil || strings.Join(enc.Needs, ",") != "aws_kms_key.k,aws_s3_bucket.b" {
		t.Fatalf("needs: %+v", enc)
	}
	out := Render(g, 200)
	for _, want := range []string{"3 resources", "1 module", "aws_kms_key", "+ aws_s3_bucket.b", "module.net"} {
		if !strings.Contains(out, want) {
			t.Errorf("render lacks %q:\n%s", want, out)
		}
	}
}
