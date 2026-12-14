package terraform

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// TestDocConstraintAndIAMPages needs the public registry; set
// TERRAFY_REGISTRY_IT=1 to run it.
func TestDocConstraintAndIAMPages(t *testing.T) {
	if os.Getenv("TERRAFY_REGISTRY_IT") == "" {
		t.Skip("TERRAFY_REGISTRY_IT not set")
	}
	r := NewRegistry(t.TempDir(), "terrafy-test")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	d, err := r.Doc(ctx, "hashicorp/google", "~> 6.0", "resources", "storage_bucket_iam_member")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(d.Version, "6.") || !strings.Contains(d.Content, "google_storage_bucket_iam_member") {
		t.Fatalf("version %s, content starts %q", d.Version, d.Content[:min(len(d.Content), 120)])
	}
}
