package terraform

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSearchTerms(t *testing.T) {
	if got := strings.Join(searchTerms("How do I use CloudFront logging v2 with S3 buckets?"), ","); got != "cloudfront,log,v2,s3,bucket" {
		t.Fatalf("terms: %s", got)
	}
}

func TestScoreContentFindsTheExampleSection(t *testing.T) {
	content := "## Example Usage\n\n### Basic\n\n```terraform\nresource \"aws_cloudfront_distribution\" \"a\" {}\n```\n\n" +
		"### With V2 logging to S3\n\n```terraform\nresource \"aws_cloudwatch_log_delivery_source\" \"x\" {}\nresource \"aws_cloudwatch_log_delivery\" \"y\" {}\n```\n\n" +
		"## Argument Reference\n\n* `logging_config` (Optional) - Legacy logging configuration.\n"
	_, heading, types, args := scoreContent(content, searchTerms("cloudfront logging v2"), []string{"cloudfront", "distribution"})
	if heading != "With V2 logging to S3" || strings.Join(types, ",") != "aws_cloudwatch_log_delivery_source,aws_cloudwatch_log_delivery" {
		t.Fatalf("heading %q types %v", heading, types)
	}
	if len(args) != 0 {
		t.Errorf("args %v", args)
	}
}

// TestSearchDocsLive asks the public registry the question an agent could
// not answer: TERRAFY_REGISTRY_IT=1.
func TestSearchDocsLive(t *testing.T) {
	if os.Getenv("TERRAFY_REGISTRY_IT") == "" {
		t.Skip("set TERRAFY_REGISTRY_IT=1 to read the Terraform registry")
	}
	r := NewRegistry(t.TempDir(), "terrafy-test")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	hits, err := r.SearchDocs(ctx, "hashicorp/aws", "6.28.0", "cloudfront logging v2", 8)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	found := false
	for _, h := range hits {
		b.WriteString(h.Type + " [" + h.Subcategory + "] " + h.Section + " " + strings.Join(h.SectionTypes, ",") + "\n")
		if h.Type == "aws_cloudfront_distribution" && strings.Contains(strings.Join(h.SectionTypes, ","), "aws_cloudwatch_log_delivery_source") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the v2 logging example was not found:\n%s", b.String())
	}
	t.Log("\n" + b.String())
}
