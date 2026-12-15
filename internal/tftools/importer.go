package tftools

import (
	"context"

	"encoding/json"
	"fmt"
	"github.com/SomnaiseResearch/terra/internal/tools"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"
)

// ImportTarget is an existing object that an import block can bring under
// Terraform.
type ImportTarget struct {
	Type string // Terraform resource type
	Name string // resource name for the import block
	ID   string // import id
}

// awsLister lists the import ids of one resource type with the AWS CLI
// (read-only). nameOf derives a readable resource name from an id.
type awsLister struct {
	args   []string
	nameOf func(id string) string
}

var lastSegment = func(sep string) func(string) string {
	return func(id string) string {
		if i := strings.LastIndex(id, sep); i >= 0 {
			return id[i+len(sep):]
		}
		return id
	}
}

var identity = func(id string) string { return id }

// awsImportable lists what discovery supports and how.
var awsImportable = map[string]awsLister{
	"aws_s3_bucket":            {[]string{"s3api", "list-buckets", "--query", "Buckets[].Name"}, identity},
	"aws_sqs_queue":            {[]string{"sqs", "list-queues", "--query", "QueueUrls"}, lastSegment("/")},
	"aws_dynamodb_table":       {[]string{"dynamodb", "list-tables", "--query", "TableNames"}, identity},
	"aws_sns_topic":            {[]string{"sns", "list-topics", "--query", "Topics[].TopicArn"}, lastSegment(":")},
	"aws_lambda_function":      {[]string{"lambda", "list-functions", "--query", "Functions[].FunctionName"}, identity},
	"aws_iam_role":             {[]string{"iam", "list-roles", "--query", "Roles[?!starts_with(Path, '/aws-service-role/')].RoleName"}, identity},
	"aws_ecr_repository":       {[]string{"ecr", "describe-repositories", "--query", "repositories[].repositoryName"}, identity},
	"aws_cloudwatch_log_group": {[]string{"logs", "describe-log-groups", "--query", "logGroups[].logGroupName"}, identity},
	"aws_kms_alias":            {[]string{"kms", "list-aliases", "--query", "Aliases[?!starts_with(AliasName, 'alias/aws/')].AliasName"}, lastSegment("/")},
}

// AWSImportableTypes lists the resource types discovery supports.
func AWSImportableTypes() []string {
	var out []string
	for t := range awsImportable {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// DiscoverAWS lists existing objects of the given types with the AWS CLI,
// keeping those whose id matches match (when set). env is the environment
// of the CLI (credentials, region, or an emulator's endpoint).
func DiscoverAWS(ctx context.Context, env []string, types []string, match *regexp.Regexp) ([]ImportTarget, error) {
	if _, err := exec.LookPath("aws"); err != nil {
		return nil, fmt.Errorf("the aws CLI is not installed")
	}
	var out []ImportTarget
	for _, t := range types {
		l, ok := awsImportable[t]
		if !ok {
			return nil, fmt.Errorf("discovery does not support %s yet (supported: %s)", t, strings.Join(AWSImportableTypes(), ", "))
		}
		cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		cmd := exec.CommandContext(cctx, "aws", append(append([]string{}, l.args...), "--output", "json")...)
		cmd.Env = env
		data, err := cmd.Output()
		cancel()
		if err != nil {
			msg := err.Error()
			if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
				msg = strings.TrimSpace(string(ee.Stderr))
			}
			return nil, fmt.Errorf("aws %s: %s", strings.Join(l.args[:2], " "), oneLine(msg, 300))
		}
		var ids []string
		if strings.TrimSpace(string(data)) != "null" {
			if err := json.Unmarshal(data, &ids); err != nil {
				return nil, fmt.Errorf("aws %s: unexpected output", strings.Join(l.args[:2], " "))
			}
		}
		for _, id := range ids {
			if match != nil && !match.MatchString(id) {
				continue
			}
			out = append(out, ImportTarget{Type: t, Name: l.nameOf(id), ID: id})
		}
	}
	return out, nil
}

var nonName = regexp.MustCompile(`[^A-Za-z0-9_]+`)

// resourceName turns an object name into a Terraform resource name.
func resourceName(s string) string {
	n := strings.Trim(nonName.ReplaceAllString(strings.ToLower(s), "_"), "_")
	if n == "" {
		n = "imported"
	}
	if n[0] >= '0' && n[0] <= '9' {
		n = "r_" + n
	}
	return n
}

// ImportBlocks renders import blocks, skipping addresses the configuration
// already declares, and gives each object a unique resource name.
func ImportBlocks(targets []ImportTarget, declared map[string]bool) (string, int) {
	used := map[string]bool{}
	for a := range declared {
		used[a] = true
	}
	var b strings.Builder
	n := 0
	for _, t := range targets {
		base := t.Type + "." + resourceName(t.Name)
		addr := base
		for i := 2; used[addr]; i++ {
			addr = fmt.Sprintf("%s_%d", base, i)
		}
		used[addr] = true
		fmt.Fprintf(&b, "import {\n  to = %s\n  id = %q\n}\n\n", addr, t.ID)
		n++
	}
	return b.String(), n
}

// ImportDiscoverTool finds existing cloud objects and writes import blocks
// for them, the first step of bringing hand-made infrastructure under
// Terraform.
type ImportDiscoverTool struct{ E *Engine }

func (ImportDiscoverTool) Name() string { return "import_discover" }
func (ImportDiscoverTool) Description() string {
	return "Find existing AWS objects of the given Terraform resource types with the AWS CLI (read-only, the user's credentials) and " +
		"return import blocks for them, skipping addresses the module already declares. Next: write the blocks to imports.tf, run " +
		"tf_plan with generate_config_out=generated.tf, then clean the generated code until the plan shows only imports. " +
		"Supported types: " + strings.Join(AWSImportableTypes(), ", ") + "."
}
func (ImportDiscoverTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"types":{"type":"array","items":{"type":"string"},"description":"Terraform resource types to look for, e.g. [\"aws_s3_bucket\", \"aws_sqs_queue\"]"},
"match":{"type":"string","description":"Regular expression; only objects whose import id matches"},
"region":{"type":"string","description":"AWS region (default: configured or the CLI's)"},
"dir":{"type":"string","description":"Module that will hold the imports (to skip declared addresses)"}},
"required":["types"],"additionalProperties":false}`)
}
func (ImportDiscoverTool) Kind() tools.Kind { return tools.KindNetwork }

type importInput struct {
	Types  []string `json:"types"`
	Match  string   `json:"match"`
	Region string   `json:"region"`
	Dir    string   `json:"dir"`
}

func (t ImportDiscoverTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in importInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	return tools.Action{Tool: "import_discover", Kind: tools.KindNetwork, Risk: tools.RiskNormal,
		Summary: "list existing " + strings.Join(in.Types, ", "), Target: "aws",
		Reasons: []string{"reads the AWS account with your credentials (list calls only)"}}, nil
}

func (t ImportDiscoverTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in importInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	if !t.E.Cfg.Cloud.AWS.Enabled {
		return tools.Errorf("cloud access for AWS is disabled in the configuration ([cloud.aws] enabled = false)")
	}
	var match *regexp.Regexp
	if in.Match != "" {
		re, err := regexp.Compile(in.Match)
		if err != nil {
			return tools.Errorf("match: %v", err)
		}
		match = re
	}
	cliEnv := tools.CommandEnv(nil)
	region := in.Region
	if region == "" {
		region = t.E.Cfg.Cloud.AWS.Region
	}
	if region != "" {
		cliEnv = append(cliEnv, "AWS_REGION="+region, "AWS_DEFAULT_REGION="+region)
	}
	if p := t.E.Cfg.Cloud.AWS.Profile; p != "" {
		cliEnv = append(cliEnv, "AWS_PROFILE="+p)
	}
	targets, err := DiscoverAWS(ctx, cliEnv, in.Types, match)
	if err != nil {
		return tools.Errorf("%v%s", err, credentialHint(err.Error()))
	}
	declared := map[string]bool{}
	if _, m, merr := t.E.ModuleDir(env, in.Dir); merr == nil {
		for _, r := range m.Resources {
			declared[r.Type+"."+r.Name] = true
		}
	}
	blocks, n := ImportBlocks(targets, declared)
	if n == 0 {
		return &tools.Result{Content: "No objects of these types found" + map[bool]string{true: " that match " + in.Match, false: ""}[in.Match != ""] + ".", Summary: "nothing to import"}
	}
	text := fmt.Sprintf("%d object(s) found. Import blocks:\n\n%s"+
		"Write them to imports.tf, then tf_plan with generate_config_out=generated.tf. Terraform writes configuration for each "+
		"import; remove computed and default values, replace hardcoded ids with references, and plan again until it shows only imports.", n, blocks)
	return &tools.Result{Content: env.Limit(text), Summary: fmt.Sprintf("%d import block(s)", n)}
}
