package tftools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// TestSearchToolLive asks the question an agent could not answer in a
// session: TERRAFY_REGISTRY_IT=1 (reads the public registry).
func TestSearchToolLive(t *testing.T) {
	if os.Getenv("TERRAFY_REGISTRY_IT") == "" {
		t.Skip("set TERRAFY_REGISTRY_IT=1 to read the Terraform registry")
	}
	root := t.TempDir()
	src := "terraform {\n  required_providers {\n    aws = {\n      source  = \"hashicorp/aws\"\n      version = \"~> 6.0\"\n    }\n    random = {\n      source = \"hashicorp/random\"\n    }\n  }\n}\n"
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(root, t.TempDir(), config.Defaults(), nil)
	env := &tools.Env{Root: root, WorkDir: root, OutputLimit: 1 << 20}
	res := SearchTool{E: e}.Run(context.Background(), env, json.RawMessage(`{"query":"cloudfront logging v2"}`))
	top := res.Content
	if i := strings.Index(top, "\n3. "); i > 0 {
		top = top[:i]
	}
	if res.IsError || !strings.Contains(top, "aws_cloudfront_distribution (resource, CloudFront)") ||
		!strings.Contains(top, `Example "With V2 logging to S3" combines: aws_cloudwatch_log_delivery_source`) ||
		!strings.Contains(top, "aws_cloudwatch_log_delivery (resource, CloudWatch Logs)") {
		t.Fatalf("the two v2 answers are not on top:\n%s", res.Content)
	}
	if strings.Contains(res.Content, "hashicorp/random") {
		t.Errorf("a helper provider was searched:\n%s", res.Content)
	}
	t.Log(res.Content)
}
