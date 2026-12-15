package graph

import (
	"strings"
	"testing"
)

func TestMermaid(t *testing.T) {
	g := &Graph{Nodes: map[string]*Node{
		"aws_s3_bucket.logs":                {Address: "aws_s3_bucket.logs", Type: "aws_s3_bucket", Mode: "managed"},
		"aws_s3_bucket_versioning.logs":     {Address: "aws_s3_bucket_versioning.logs", Type: "aws_s3_bucket_versioning", Mode: "managed", Needs: []string{"aws_s3_bucket.logs"}},
		"data.aws_iam_policy_document.read": {Address: "data.aws_iam_policy_document.read", Type: "aws_iam_policy_document", Mode: "data"},
		"module.network":                    {Address: "module.network", Type: "./modules/network", Mode: "module"},
	}}
	out := Mermaid(g)
	for _, want := range []string{
		"flowchart LR",
		`["aws_s3_bucket.logs"]`,
		`[/"data.aws_iam_policy_document.read"/]`,
		`[["module.network"]]`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Count(out, " --> ") != 1 {
		t.Errorf("expected one edge:\n%s", out)
	}
}
