package tftools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// MocksTool writes mock data for terraform test.
type MocksTool struct{ E *Engine }

func (MocksTool) Name() string { return "tf_mocks" }
func (MocksTool) Description() string {
	return "Write mock data for terraform test before writing .tftest.hcl files with mock_provider: a mock provider fills " +
		"computed values with random strings, and providers still check formats during plan, so a role ARN, a policy JSON from " +
		"aws_iam_policy_document, a CIDR block or a Cognito pool id read from another object fails as \"invalid ARN\" or " +
		"\"invalid JSON\". This writes tests/mocks/<provider>/terrafy.tfmock.hcl in the module with plausible values for every " +
		"attribute the module reads (the ARN of the right service, valid policy JSON, CIDRs, EC2 ids, domain names, endpoints) " +
		"and returns the mock_provider blocks to put in the test files."
}
func (MocksTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string","description":"Module the tests are for; default the project root"},
"write":{"type":"boolean","description":"Write the files (default true); false only shows them"}},
"additionalProperties":false}`)
}
func (MocksTool) Kind() tools.Kind { return tools.KindEdit }

type mocksInput struct {
	Dir   string `json:"dir"`
	Write *bool  `json:"write"`
}

func (t MocksTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in mocksInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	dir, _ := env.Resolve(in.Dir)
	a := tools.Action{Tool: "tf_mocks", Kind: tools.KindEdit, Risk: tools.RiskNormal, Target: env.Rel(dir), RuleHint: "tf_mocks",
		Summary: "Write test mock data for " + env.Rel(dir), Paths: []string{filepath.Join(dir, "tests", "mocks")}}
	if in.Write != nil && !*in.Write {
		a.Kind, a.Risk, a.Paths = tools.KindRead, tools.RiskSafe, nil
		a.Summary = "Show test mock data for " + env.Rel(dir)
	}
	return a, nil
}

func (t MocksTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in mocksInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	dir, m, err := t.E.ModuleDir(env, in.Dir)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	data := terraform.MockData(m)
	if len(data) == 0 {
		return &tools.Result{Content: "The module reads no attribute whose format providers check; mock_provider blocks without data are enough.", Summary: "no mock data needed"}
	}
	write := in.Write == nil || *in.Write
	locals := make([]string, 0, len(data))
	for l := range data {
		locals = append(locals, l)
	}
	sort.Strings(locals)
	var b strings.Builder
	var changed []string
	for _, l := range locals {
		path := filepath.Join(dir, "tests", "mocks", l, "terrafy.tfmock.hcl")
		if write {
			if env.Checkpoints != nil {
				env.Checkpoints.Snapshot(path)
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return tools.Errorf("%v", err)
			}
			if err := os.WriteFile(path, []byte(data[l]), 0o644); err != nil {
				return tools.Errorf("%v", err)
			}
			changed = append(changed, path)
			fmt.Fprintf(&b, "Wrote %s:\n", env.Rel(path))
		} else {
			fmt.Fprintf(&b, "%s would hold:\n", env.Rel(path))
		}
		b.WriteString(data[l] + "\n")
	}
	b.WriteString("Use them in every .tftest.hcl of the module (the path is relative to the module):\n")
	for _, l := range locals {
		fmt.Fprintf(&b, "mock_provider %q {\n  source = \"./tests/mocks/%s\"\n}\n", l, l)
	}
	b.WriteString("Values the tests assert on can still be set per run with override_resource or override_data.")
	return &tools.Result{Content: env.Limit(b.String()), Summary: fmt.Sprintf("mock data for %s", strings.Join(locals, ", ")), Changed: changed}
}
