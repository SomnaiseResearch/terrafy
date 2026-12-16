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
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/policy"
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

// A miss fetches the service again when the copy is older than a few
// minutes: an action launched today is not reported as wrong.
func TestCheckRefetchesOnMiss(t *testing.T) {
	calls := 0
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			var list []map[string]string
			list = append(list, map[string]string{"service": "s3", "url": srv.URL + "/s3.json"})
			for i := 0; i < 100; i++ {
				list = append(list, map[string]string{"service": fmt.Sprintf("svc%d", i), "url": srv.URL + "/none"})
			}
			_ = json.NewEncoder(w).Encode(list)
		case "/s3.json":
			calls++
			if calls == 1 {
				_, _ = w.Write([]byte(`{"Name":"s3","Actions":[{"Name":"GetObject"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"Name":"s3","Actions":[{"Name":"GetObject"},{"Name":"PutNewThing"}]}`))
		}
	}))
	defer srv.Close()
	old := BaseURL
	BaseURL = srv.URL + "/"
	defer func() { BaseURL = old }()
	dir := t.TempDir()
	if _, err := New(dir).Check(context.Background(), []string{"s3:GetObject"}); err != nil {
		t.Fatal(err)
	}
	// Age the cached copy beyond the miss threshold.
	past := time.Now().Add(-20 * time.Minute)
	_ = os.Chtimes(filepath.Join(dir, "service-s3.json"), past, past)
	problems, err := New(dir).Check(context.Background(), []string{"s3:PutNewThing", "*:*"})
	if err != nil || len(problems) != 0 {
		t.Fatalf("problems %v err %v (calls %d)", problems, err, calls)
	}
}

// Without the network an old copy is used and marked stale; an answer that
// is not the reference is never used or cached.
func TestStaleAndInvalidAnswers(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer bad.Close()
	old := BaseURL
	defer func() { BaseURL = old }()
	BaseURL = bad.URL + "/"
	dir := t.TempDir()
	if _, err := New(dir).Check(context.Background(), []string{"s3:GetObject"}); err == nil {
		t.Error("an answer that is not the index was used")
	}
	if _, err := os.Stat(filepath.Join(dir, "index.json")); err == nil {
		t.Error("an invalid answer was cached")
	}

	srv := fakeReference(t)
	BaseURL = srv.URL + "/"
	if _, err := New(dir).Check(context.Background(), []string{"s3:GetObject"}); err != nil {
		t.Fatal(err)
	}
	long := time.Now().Add(-48 * time.Hour)
	for _, f := range []string{"index.json", "service-s3.json"} {
		_ = os.Chtimes(filepath.Join(dir, f), long, long)
	}
	BaseURL = "http://127.0.0.1:9/"
	ref := New(dir)
	problems, err := ref.Check(context.Background(), []string{"s3:GetObjekt"})
	if err != nil || len(problems) != 1 || !ref.Stale() {
		t.Errorf("offline with an old copy: problems %v err %v stale %v", problems, err, ref.Stale())
	}
}

func TestExtractionSkipsConditionKeysAndComments(t *testing.T) {
	src := `jsonencode({
    Statement = [{
      # Action = "s3:Bogus"
      Action    = ["s3:GetObject"]
      Condition = { StringEquals = { "aws:ResourceTag/Action" = "deploy" } }
    }]
  })`
	got := sourceActions(src)
	if len(got) != 1 || got[0] != "s3:GetObject" {
		t.Errorf("actions %v", got)
	}
}

func TestExpand(t *testing.T) {
	srv := fakeReference(t)
	old := BaseURL
	BaseURL = srv.URL + "/"
	defer func() { BaseURL = old }()
	ref := New(t.TempDir())
	acts, err := ref.Expand(context.Background(), "s3:Get*")
	if err != nil || len(acts) != 1 || acts[0].Name != "s3:GetObject" {
		t.Fatalf("s3:Get*: %+v %v", acts, err)
	}
	if acts, _ := ref.Expand(context.Background(), "s3:*"); len(acts) != 4 {
		t.Errorf("s3:*: %+v", acts)
	}
	if acts, _ := ref.Expand(context.Background(), "*"); len(acts) != 0 {
		t.Errorf("*: %+v", acts)
	}
}
