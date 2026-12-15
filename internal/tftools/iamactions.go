package tftools

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/iamref"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// IAMActionsTool looks up AWS IAM actions in the service authorization
// reference, so least-privilege policies use actions that exist.
type IAMActionsTool struct{ E *Engine }

func (IAMActionsTool) Name() string { return "aws_iam_actions" }
func (IAMActionsTool) Description() string {
	return "Look up AWS IAM actions in the AWS service authorization reference: a service's actions that match a pattern, with " +
		"access level (Read, Write, List, Tagging, Permissions management), resource types and their ARN formats, and the actions that authorize given " +
		"API operations (DeleteBucketOwnershipControls is authorized by s3:PutBucketOwnershipControls). Use it while writing " +
		"least-privilege policies instead of guessing action names; the quality gate rejects actions that do not exist (TFY-AWS-024)."
}
func (IAMActionsTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"service":{"type":"string","description":"Service prefix, e.g. s3, dynamodb, iam, ec2"},
"match":{"type":"string","description":"Case-insensitive regular expression on action names, e.g. Bucket(Policy|Versioning) or ^Get"},
"operations":{"type":"array","items":{"type":"string"},"description":"API operation names to map to the actions that authorize them"}},
"required":["service"],"additionalProperties":false}`)
}
func (IAMActionsTool) Kind() tools.Kind   { return tools.KindNetwork }
func (IAMActionsTool) ParallelSafe() bool { return true }
func (t IAMActionsTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in iamActionsInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	return tools.Action{Tool: "aws_iam_actions", Kind: tools.KindNetwork, Risk: tools.RiskSafe,
		Summary: "Look up " + in.Service + " IAM actions", Target: "servicereference.us-east-1.amazonaws.com"}, nil
}

type iamActionsInput struct {
	Service    string   `json:"service"`
	Match      string   `json:"match"`
	Operations []string `json:"operations"`
}

func (t IAMActionsTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in iamActionsInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	if strings.TrimSpace(in.Service) == "" {
		return tools.Errorf("service is required, e.g. s3")
	}
	if t.E.Cfg.Policy.IAMActions == "off" {
		return tools.Errorf("the IAM action reference is turned off in the configuration ([policy] iam_actions = \"off\")")
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	text, err := iamref.New(filepath.Join(t.E.Home, "cache", "iam-reference")).Lookup(cctx, in.Service, in.Match, in.Operations)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	return &tools.Result{Content: env.Limit(text), Summary: fmt.Sprintf("%s actions", strings.ToLower(in.Service))}
}
