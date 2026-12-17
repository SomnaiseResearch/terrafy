package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestThreadReplyNeedsAComment(t *testing.T) {
	if _, err := (GitHubTool{}).Describe(&Env{}, json.RawMessage(`{"op":"thread_reply","body":"done"}`)); err == nil {
		t.Error("a reply without comment_id was accepted")
	}
	a, err := GitHubTool{}.Describe(&Env{}, json.RawMessage(`{"op":"thread_reply","body":"Addressed in abc123","comment_id":42}`))
	if err != nil || a.Risk != RiskDangerous {
		t.Errorf("reply: %+v %v", a, err)
	}
	a, err = GitHubTool{}.Describe(&Env{}, json.RawMessage(`{"op":"review_threads","number":84}`))
	if err != nil || a.Risk != RiskSafe {
		t.Errorf("threads: %+v %v", a, err)
	}
}

// TestReviewThreadsLive reads the inline review comments of a merged pull
// request of this repository: TERRAFY_GITHUB_IT=<number> (needs gh auth).
func TestReviewThreadsLive(t *testing.T) {
	n := os.Getenv("TERRAFY_GITHUB_IT")
	if n == "" {
		t.Skip("set TERRAFY_GITHUB_IT=<pull request number> to read its review threads with gh")
	}
	root, _ := filepath.Abs("../..")
	res := GitHubTool{}.Run(context.Background(), &Env{Root: root, WorkDir: root, OutputLimit: 1 << 20}, json.RawMessage(`{"op":"review_threads","number":`+n+`}`))
	if res.IsError || !strings.Contains(res.Content, "review thread(s)") && !strings.Contains(res.Content, "no inline review comments") {
		t.Fatalf("%+v", res)
	}
	t.Log(res.Content)
}
