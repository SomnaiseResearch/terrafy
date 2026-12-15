package iamref

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terra/internal/policy"
)

// fakeReference serves an index of 100 services (the index check wants a
// realistic size) with real data for s3 and sts.
func fakeReference(t *testing.T) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			var list []map[string]string
			for _, s := range []string{"s3", "sts"} {
				list = append(list, map[string]string{"service": s, "url": srv.URL + "/v1/" + s + "/" + s + ".json"})
			}
			for i := 0; i < 100; i++ {
				list = append(list, map[string]string{"service": fmt.Sprintf("svc%d", i), "url": srv.URL + "/none"})
			}
			_ = json.NewEncoder(w).Encode(list)
		case "/v1/s3/s3.json":
			_, _ = w.Write([]byte(`{"Name":"s3","Actions":[{"Name":"GetObject"},{"Name":"PutObject"},{"Name":"ListBucket"},{"Name":"PutBucketOwnershipControls"}],
"Operations":[{"Name":"DeleteBucketOwnershipControls","AuthorizedActions":[{"Name":"PutBucketOwnershipControls","Service":"s3"}]}]}`))
		case "/v1/sts/sts.json":
			_, _ = w.Write([]byte(`{"Name":"sts","Actions":[{"Name":"AssumeRole"},{"Name":"AssumeRoleWithWebIdentity"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestCheck(t *testing.T) {
	srv := fakeReference(t)
	old := BaseURL
	BaseURL = srv.URL + "/"
	defer func() { BaseURL = old }()
	ref := New(t.TempDir())
	problems, err := ref.Check(context.Background(), []string{
		"s3:GetObject", "S3:getobject", "s3:Get*", "s3:*", "*", "sts:AssumeRole",
		"s3:DeleteBucketOwnershipControls", "s3:GetObjekt", "s3:Delete*", "s4:GetObject", "GetObject",
		"s3:${local.action}",
	})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range problems {
		got[p.Action] = p.Message + " " + p.Hint
	}
	want := map[string]string{
		"s3:DeleteBucketOwnershipControls": "authorized by s3:PutBucketOwnershipControls",
		"s3:GetObjekt":                     "Did you mean s3:GetObject?",
		"s3:Delete*":                       "matches no s3 action",
		"s4:GetObject":                     `no service with the prefix "s4"`,
		"GetObject":                        "Actions look like service:Action",
	}
	if len(got) != len(want) {
		t.Errorf("problems %v", got)
	}
	for a, frag := range want {
		if !strings.Contains(got[a], frag) {
			t.Errorf("%s: %q lacks %q", a, got[a], frag)
		}
	}
}

func TestCheckOffline(t *testing.T) {
	old := BaseURL
	BaseURL = "http://127.0.0.1:9/"
	defer func() { BaseURL = old }()
	problems, err := New(t.TempDir()).Check(context.Background(), []string{"s3:Nope"})
	if err == nil || len(problems) != 0 {
		t.Fatalf("offline: problems %v, err %v", problems, err)
	}
}

func TestActionsFromConfig(t *testing.T) {
	dir := t.TempDir()
	src := `
resource "aws_s3_bucket" "b" {
  bucket = "data"
}

data "aws_iam_policy_document" "read" {
  statement {
    actions   = ["s3:GetObject", "s3:ListBucket"]
    resources = ["*"]
  }
}

resource "aws_iam_policy" "known" {
  name   = "known"
  policy = jsonencode({
    Version   = "2012-10-17"
    Statement = [{ Effect = "Allow", Action = "s3:PutObject", Resource = "*" }]
  })
}

resource "aws_iam_role_policy" "unknown" {
  role = "r"
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = ["s3:DeleteBucketOwnershipControls", "s3:GetObject"]
      Resource  = aws_s3_bucket.b.arn
      Condition = { StringEquals = { "aws:SourceAccount" = "123" } }
    }]
  })
}

resource "aws_wafv2_web_acl" "acl" {
  name  = "acl"
  scope = "REGIONAL"
  default_action {
    allow {}
  }
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := policy.FromConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, u := range Actions(in) {
		got = append(got, u.Address+" "+u.Action)
	}
	text := strings.Join(got, "\n")
	for _, want := range []string{
		"data.aws_iam_policy_document.read s3:GetObject",
		"data.aws_iam_policy_document.read s3:ListBucket",
		"aws_iam_policy.known s3:PutObject",
		"aws_iam_role_policy.unknown s3:DeleteBucketOwnershipControls",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "aws:SourceAccount") || strings.Contains(text, "wafv2") {
		t.Errorf("condition keys or WAF actions taken for IAM actions:\n%s", text)
	}
}

func TestLookup(t *testing.T) {
	srv := fakeReference(t)
	old := BaseURL
	BaseURL = srv.URL + "/"
	defer func() { BaseURL = old }()
	ref := New(t.TempDir())
	text, err := ref.Lookup(context.Background(), "s3", "Object$", []string{"DeleteBucketOwnershipControls", "GetObject", "Nope"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"s3: 2 of 4 actions match", "s3:GetObject  Read", "s3:PutObject  Read",
		"DeleteBucketOwnershipControls -> s3:PutBucketOwnershipControls",
		"GetObject -> s3:GetObject (an action of the same name)",
		"Nope -> not an operation of s3",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if _, err := ref.Lookup(context.Background(), "s4", "", nil); err == nil {
		t.Error("unknown prefix accepted")
	}
}
