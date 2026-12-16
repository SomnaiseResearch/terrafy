package tftools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/audit"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// CloudTool reads cloud context with the official CLIs. The model passes
// structured parameters; Terrafy builds the command, so only read
// operations can run.
type CloudTool struct{ E *Engine }

func (CloudTool) Name() string { return "cloud_context" }
func (CloudTool) Description() string {
	return "Read-only access to the user's cloud accounts through the aws, az and gcloud CLIs with their existing login. " +
		"op=identity shows which account, subscription or project is active. op=inventory lists existing resources (optionally of " +
		"one type and region) so you can reference or import them instead of creating duplicates. op=describe returns the full " +
		"configuration of one resource, useful for writing import blocks and matching code. op=history lists who changed one object, " +
		"newest first, from the cloud's audit log (CloudTrail, the Azure Activity Log, Google Cloud's audit logs): principal, operation, " +
		"time and client (console, CLI, SDK or Terraform), for drift and incidents. Nothing is ever changed."
}
func (CloudTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"cloud":{"type":"string","enum":["aws","azure","gcp"]},
"op":{"type":"string","enum":["identity","inventory","describe","history"]},
"type":{"type":"string","description":"aws: CloudFormation type such as AWS::EC2::VPC; azure: resource type such as Microsoft.Storage/storageAccounts; gcp: asset type such as storage.googleapis.com/Bucket"},
"id":{"type":"string","description":"describe: aws identifier (for example vpc-123), azure resource id, gcp asset name; history: what the audit log knows the object by (aws: an ID or name such as sg-123 or a bucket name; azure: the resource ID; gcp: the resource name such as projects/p/global/firewalls/allow-ssh)"},
"region":{"type":"string","description":"aws region"},
"scope":{"type":"string","description":"azure resource group or gcp project id"}},
"required":["cloud","op"],"additionalProperties":false}`)
}
func (CloudTool) Kind() tools.Kind   { return tools.KindNetwork }
func (CloudTool) ParallelSafe() bool { return true }

type cloudInput struct {
	Cloud  string `json:"cloud"`
	Op     string `json:"op"`
	Type   string `json:"type"`
	ID     string `json:"id"`
	Region string `json:"region"`
	Scope  string `json:"scope"`
}

var safeArg = regexp.MustCompile(`^[A-Za-z0-9:/._\-@=,]*$`)

func (in cloudInput) validate() error {
	for _, v := range []string{in.Type, in.ID, in.Region, in.Scope} {
		if !safeArg.MatchString(v) {
			return fmt.Errorf("invalid characters in %q", v)
		}
	}
	return nil
}

// auditQuery is the audit log query of op=history.
func (t CloudTool) auditQuery(in cloudInput) audit.Query {
	cc := t.E.Cfg.Cloud
	q := audit.Query{Cloud: in.Cloud, Names: []string{in.ID}, Region: in.Region, Project: in.Scope}
	switch in.Cloud {
	case "aws":
		if q.Region == "" {
			q.Region = cc.AWS.Region
		}
		q.Profile = cc.AWS.Profile
	case "gcp":
		if q.Project == "" {
			q.Project = cc.GCP.Project
		}
	}
	return q
}

func (t CloudTool) command(in cloudInput) ([]string, error) {
	if err := in.validate(); err != nil {
		return nil, err
	}
	cc := t.E.Cfg.Cloud
	if in.Op == "history" {
		switch {
		case in.ID == "":
			return nil, fmt.Errorf("history needs id: what the audit log knows the object by")
		case in.Cloud == "aws" && !cc.AWS.Enabled, in.Cloud == "azure" && !cc.Azure.Enabled, in.Cloud == "gcp" && !cc.GCP.Enabled:
			return nil, fmt.Errorf("cloud context for %s is disabled in the configuration", cloudName(in.Cloud))
		}
		if args := audit.Command(t.auditQuery(in), in.ID); args != nil {
			return args, nil
		}
	}
	switch in.Cloud {
	case "aws":
		if !cc.AWS.Enabled {
			return nil, fmt.Errorf("cloud context for AWS is disabled in the configuration ([cloud.aws] enabled = false)")
		}
		if in.Region == "" {
			in.Region = cc.AWS.Region
		}
		region := []string{}
		if in.Region != "" {
			region = []string{"--region", in.Region}
		}
		if cc.AWS.Profile != "" {
			region = append(region, "--profile", cc.AWS.Profile)
		}
		switch in.Op {
		case "identity":
			// The same profile as inventory and describe, or the identity
			// names another account than the one they read.
			return append([]string{"aws", "sts", "get-caller-identity", "--output", "json"}, region...), nil
		case "inventory":
			if in.Type != "" {
				return append([]string{"aws", "cloudcontrol", "list-resources", "--type-name", in.Type, "--output", "json"}, region...), nil
			}
			return append([]string{"aws", "resourcegroupstaggingapi", "get-resources", "--output", "json"}, region...), nil
		case "describe":
			if in.Type == "" || in.ID == "" {
				return nil, fmt.Errorf("describe needs type and id")
			}
			return append([]string{"aws", "cloudcontrol", "get-resource", "--type-name", in.Type, "--identifier", in.ID, "--output", "json"}, region...), nil
		}
	case "azure":
		if !cc.Azure.Enabled {
			return nil, fmt.Errorf("cloud context for Azure is disabled in the configuration ([cloud.azure] enabled = false)")
		}
		sub := []string{}
		if cc.Azure.Subscription != "" {
			sub = []string{"--subscription", cc.Azure.Subscription}
		}
		switch in.Op {
		case "identity":
			return append([]string{"az", "account", "show", "-o", "json"}, sub...), nil
		case "inventory":
			cmd := append([]string{"az", "resource", "list", "-o", "json"}, sub...)
			if in.Scope != "" {
				cmd = append(cmd, "--resource-group", in.Scope)
			}
			if in.Type != "" {
				cmd = append(cmd, "--resource-type", in.Type)
			}
			return cmd, nil
		case "describe":
			if in.ID == "" {
				return nil, fmt.Errorf("describe needs the resource id")
			}
			return append([]string{"az", "resource", "show", "--ids", in.ID, "-o", "json"}, sub...), nil
		}
	case "gcp":
		if !cc.GCP.Enabled {
			return nil, fmt.Errorf("cloud context for Google Cloud is disabled in the configuration ([cloud.gcp] enabled = false)")
		}
		if in.Scope == "" {
			in.Scope = cc.GCP.Project
		}
		switch in.Op {
		case "identity":
			return []string{"gcloud", "config", "list", "--format=json"}, nil
		case "inventory", "describe":
			if in.Scope == "" {
				return nil, fmt.Errorf("gcp needs scope = project id (or [cloud.gcp] project in the configuration)")
			}
			cmd := []string{"gcloud", "asset", "search-all-resources", "--scope=projects/" + in.Scope, "--format=json"}
			if in.Type != "" {
				cmd = append(cmd, "--asset-types="+in.Type)
			}
			if in.Op == "describe" && in.ID != "" {
				cmd = append(cmd, "--query=name:"+in.ID)
			}
			return cmd, nil
		}
	}
	return nil, fmt.Errorf("unsupported cloud %q or op %q", in.Cloud, in.Op)
}

func (t CloudTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in cloudInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	cmd, err := t.command(in)
	if err != nil {
		return tools.Action{}, err
	}
	return tools.Action{Tool: "cloud_context", Kind: tools.KindNetwork, Risk: tools.RiskNormal,
		Summary: in.Cloud + " " + in.Op, Target: in.Cloud, Preview: strings.Join(cmd, " "), RuleHint: "cloud_context",
		Reasons: []string{"reads your cloud account with your credentials (read only)"}}, nil
}

func (t CloudTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in cloudInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	argv, err := t.command(in)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	if _, err := exec.LookPath(argv[0]); err != nil {
		return tools.Errorf("%s CLI is not installed; tell the user or work without cloud context", argv[0])
	}
	if in.Op == "history" {
		return t.history(ctx, env, in)
	}
	cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, argv[0], argv[1:]...)
	cmd.Env = tools.CommandEnv(env.ExtraEnv)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		if IsCredentialError(msg) {
			// Missing credentials are a fact about this machine, not a
			// failed tool: shown as an error, they looked like a mistake
			// of the user, who needs none for the sandbox.
			return &tools.Result{
				Content: fmt.Sprintf("No usable %s credentials on this machine (%s: %s). Writing code, validating and offline plans need none, "+
					"and neither does the AWS sandbox; real plans and applies do. Mention it only when the user wants to work with a real "+
					"account, and do not set up credentials yourself.", cloudName(in.Cloud), strings.Join(argv[:3], " "), firstLine(msg)),
				Summary: "no " + cloudName(in.Cloud) + " credentials on this machine",
			}
		}
		return tools.Errorf("%s failed: %s", strings.Join(argv[:3], " "), msg)
	}
	text := out.String()
	// Compact JSON to save context.
	var v any
	if json.Unmarshal(out.Bytes(), &v) == nil {
		if data, err := json.Marshal(v); err == nil {
			text = string(data)
		}
	}
	return &tools.Result{Content: env.Limit(text), Summary: fmt.Sprintf("%s %s (%d bytes)", in.Cloud, in.Op, len(text))}
}

// history lists the changes the cloud's audit log records for one object.
func (t CloudTool) history(ctx context.Context, env *tools.Env, in cloudInput) *tools.Result {
	run := func(ctx context.Context, args []string) ([]byte, error) {
		cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		cmd := exec.CommandContext(cctx, args[0], args[1:]...)
		cmd.Env = tools.CommandEnv(env.ExtraEnv)
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		if err := cmd.Run(); err != nil {
			msg := strings.TrimSpace(errb.String())
			if msg == "" {
				msg = err.Error()
			}
			return nil, fmt.Errorf("%s: %s", strings.Join(args[:3], " "), firstLine(msg))
		}
		return out.Bytes(), nil
	}
	events, err := audit.Changes(ctx, run, t.auditQuery(in))
	if err != nil {
		if IsCredentialError(err.Error()) {
			return &tools.Result{Content: "No usable " + cloudName(in.Cloud) + " credentials on this machine to read the audit log: " + err.Error(), Summary: "no credentials"}
		}
		return tools.Errorf("%v", err)
	}
	if len(events) == 0 {
		return &tools.Result{Content: fmt.Sprintf("The %s audit log names no change to %s in the last 90 days.", cloudName(in.Cloud), in.ID), Summary: "no changes logged"}
	}
	var b strings.Builder
	if last, ok := audit.LastOutside(events); ok {
		fmt.Fprintf(&b, "Last change outside Terraform: %s.\n\n", last)
	} else {
		b.WriteString("Every logged change came from Terraform or OpenTofu.\n\n")
	}
	fmt.Fprintf(&b, "%d change(s), newest first:\n", len(events))
	for i, e := range events {
		if i == 25 {
			fmt.Fprintf(&b, "... and %d more\n", len(events)-25)
			break
		}
		fmt.Fprintf(&b, "- %s\n", e)
	}
	return &tools.Result{Content: env.Limit(b.String()), Summary: fmt.Sprintf("%s history: %d change(s)", in.Cloud, len(events))}
}

// cloudName is how a cloud is called in messages.
func cloudName(cloud string) string {
	if n := CloudName(cloud); n != "" {
		return n
	}
	return cloud
}

// CloudName names a cloud id (aws, azure, gcp) for people; "" for auto,
// empty or unknown ids.
func CloudName(cloud string) string {
	switch cloud {
	case "aws":
		return "AWS"
	case "azure":
		return "Azure"
	case "gcp", "google":
		return "Google Cloud"
	}
	return ""
}

// firstLine is the first non-empty line of s, cut to 200 bytes.
func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			if len(l) > 200 {
				l = l[:200] + "..."
			}
			return l
		}
	}
	return ""
}
