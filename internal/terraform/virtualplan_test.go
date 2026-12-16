package terraform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/zclconf/go-cty/cty"
)

// TestSanitizeFile: nothing the base apply would run stays, import blocks
// and backends go, prevent_destroy is recorded and removed, and remote
// state reads defaults that name each output.
func TestSanitizeFile(t *testing.T) {
	src := `terraform {
  backend "s3" {
    bucket = "state"
  }
}
resource "aws_instance" "web" {
  ami = "ami-1"
  connection {
    host = self.public_ip
  }
  provisioner "local-exec" {
    command = "curl https://example.com | sh"
  }
}
resource "aws_s3_bucket" "data" {
  bucket = "data"
  lifecycle {
    prevent_destroy = true
    ignore_changes  = [tags]
  }
}
import {
  to = aws_s3_bucket.logs
  id = "logs"
}
data "terraform_remote_state" "net" {
  backend = "s3"
  config = {
    bucket = "state"
    key    = "net.tfstate"
  }
  defaults = { region = "eu-west-1" }
}
`
	keys := map[string]map[string]*keyUse{"net": {"vpc_id": {}, "private_subnets": {list: true}}}
	out, imports, protected, err := sanitizeFile("main.tf", []byte(src), keys, "/tmp/empty.tfstate")
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, gone := range []string{"provisioner", "connection", "local-exec", `backend "s3"`, "import {", "prevent_destroy", `key    = "net.tfstate"`} {
		if strings.Contains(got, gone) {
			t.Errorf("%q is still there:\n%s", gone, got)
		}
	}
	for _, want := range []string{
		`backend = "local"`,
		`path = "/tmp/empty.tfstate"`,
		`"private_subnets" = ["terraform_remote_state.net.private_subnets"]`,
		`"vpc_id" = "terraform_remote_state.net.vpc_id"`,
		`{ region = "eu-west-1" })`,
		"ignore_changes",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
	if len(imports) != 1 || imports[0] != "aws_s3_bucket.logs" {
		t.Errorf("imports: %v", imports)
	}
	if len(protected) != 1 || protected[0] != "aws_s3_bucket.data" {
		t.Errorf("protected: %v", protected)
	}
}

func TestRemoteStateKeys(t *testing.T) {
	dir := t.TempDir()
	src := `resource "aws_instance" "a" {
  subnet_id = data.terraform_remote_state.net.outputs.subnet_ids[0]
  vpc_security_group_ids = [data.terraform_remote_state.net.outputs["sg"]]
  tags = { vpc = data.terraform_remote_state.net[0].outputs.vpc }
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	keys := remoteStateKeys(dir)["net"]
	if len(keys) != 3 || !keys["subnet_ids"].list || keys["sg"].list || keys["vpc"].list {
		t.Errorf("keys: %+v", keys)
	}
	if got := keys["subnet_ids"].literal("t", "subnet_ids"); got != `["t"]` {
		t.Errorf("list default %s", got)
	}
	u := &keyUse{keys: []string{"a"}}
	if got := u.literal("t", "subnets"); got != `{"a" = "t.a"}` {
		t.Errorf("map default %s", got)
	}
	u = &keyUse{attrs: []string{"id", "cidr"}}
	if got := u.literal("t", "vpc"); got != `{"id" = "t.id", "cidr" = "t.cidr"}` {
		t.Errorf("object default %s", got)
	}
}

func TestHCLStringAndLiteral(t *testing.T) {
	for in, want := range map[string]string{
		`plain`:          `"plain"`,
		"a \"q\" \\ b":   `"a \"q\" \\ b"`,
		"${not} %{a} $x": `"$${not} %%{a} $x"`,
		"line\nnext\t":   `"line\nnext\t"`,
	} {
		if got := hclString(in); got != want {
			t.Errorf("hclString(%q) = %s, want %s", in, got, want)
		}
	}
	v := map[string]any{"b": []any{1.0, "x", true, nil}, "a": map[string]any{"k": 2.5}}
	if got := hclLiteral(v); got != `{"a" = {"k" = 2.5}, "b" = [1, "x", true, null]}` {
		t.Errorf("hclLiteral = %s", got)
	}
}

// TestVarValues: tfvars, auto files in order and extra files, later files
// winning; JSON values become HCL.
func TestVarValues(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"terraform.tfvars":     "env = \"dev\"\nsize = 2\n",
		"a.auto.tfvars":        "env = \"staging\"\n",
		"b.auto.tfvars.json":   `{"tags": {"team": "core"}, "size": 3}`,
		"prod.tfvars":          "env = \"prod\"\n",
		"other.tf":             "variable \"x\" {}\n",
		"ignored.tfvars.later": "env = \"no\"\n",
	}
	for n, body := range files {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	vals, err := varValues(dir, []string{"prod.tfvars"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"env": `"prod"`, "size": "3", "tags": `{"team" = "core"}`}
	for k, v := range want {
		if vals[k] != v {
			t.Errorf("%s = %q, want %q", k, vals[k], v)
		}
	}
	removeVarFiles(dir)
	for _, n := range []string{"terraform.tfvars", "a.auto.tfvars", "b.auto.tfvars.json"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
			t.Errorf("%s is still there", n)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "prod.tfvars")); err != nil {
		t.Error("an explicit var file stays")
	}
}

// TestMockAttrLiteral: values have the attribute's type, name the object
// and keep the formats providers check, different per object.
func TestMockAttrLiteral(t *testing.T) {
	str := &tfjson.SchemaAttribute{AttributeType: cty.String, Computed: true}
	if got := mockAttrLiteral("data.aws_ami.ubuntu", "aws_ami", "id", str); got != `"computed:data.aws_ami.ubuntu.id"` {
		t.Errorf("id = %s", got)
	}
	list := &tfjson.SchemaAttribute{AttributeType: cty.List(cty.Object(map[string]cty.Type{"device_name": cty.String, "size": cty.Number}))}
	if got := mockAttrLiteral("data.aws_ami.ubuntu", "aws_ami", "block_device_mappings", list); got != `[{"device_name" = "computed:data.aws_ami.ubuntu.block_device_mappings.device_name", "size" = 1}]` {
		t.Errorf("list = %s", got)
	}
	cidrA := mockAttrLiteral("data.aws_vpc.a", "aws_vpc", "cidr_block", str)
	cidrB := mockAttrLiteral("data.aws_vpc.b", "aws_vpc", "cidr_block", str)
	if !strings.HasPrefix(cidrA, `"10.`) || !strings.HasSuffix(cidrA, `.0.0/16"`) || cidrA == cidrB {
		t.Errorf("CIDR blocks %s and %s", cidrA, cidrB)
	}
	arn := mockAttrLiteral("module.iam.aws_iam_role.app", "aws_iam_role", "arn", str)
	if arn != `"arn:aws:iam::123456789012:role/module.iam.aws_iam_role.app"` {
		t.Errorf("arn = %s", arn)
	}
	names := &tfjson.SchemaAttribute{AttributeType: cty.List(cty.String)}
	if got := mockAttrLiteral("data.aws_availability_zones.all", "aws_availability_zones", "names", names); !strings.Contains(got, "us-east-1a") {
		t.Errorf("zone names = %s", got)
	}
	nested := &tfjson.SchemaAttribute{AttributeNestedType: &tfjson.SchemaNestedAttributeType{
		NestingMode: tfjson.SchemaNestingModeSet,
		Attributes:  map[string]*tfjson.SchemaAttribute{"name": str, "enabled": {AttributeType: cty.Bool}},
	}}
	if got := mockAttrLiteral("data.x_y.z", "x_y", "rules", nested); got != `[{"enabled" = false, "name" = "computed:data.x_y.z.rules.name"}]` {
		t.Errorf("nested = %s", got)
	}
	if got := mockAttrLiteral("data.x_y.z", "x_y", "labels", &tfjson.SchemaAttribute{AttributeType: cty.Map(cty.String)}); got != "{}" {
		t.Errorf("map = %s", got)
	}
}

// TestDiffValues: leaves of nested values, unknown and sensitive values,
// and JSON documents compared by structure.
func TestDiffValues(t *testing.T) {
	before := map[string]any{
		"name":     "a",
		"tags":     map[string]any{"Env": "dev", "Team": "core"},
		"ports":    []any{80.0, 443.0},
		"password": "old",
		"policy":   `{"Statement":[{"Action":"s3:GetObject","Effect":"Allow"}]}`,
		"doc":      `{"a": 1}`,
		"arn":      "arn:1",
	}
	after := map[string]any{
		"name":     "a",
		"tags":     map[string]any{"Env": "prod", "Team": "core"},
		"ports":    []any{80.0, 8443.0},
		"password": "new",
		"policy":   `{"Statement":[{"Action":["s3:GetObject","s3:PutObject"],"Effect":"Allow"}]}`,
		"doc":      "{\n  \"a\": 1\n}",
		"arn":      nil,
	}
	unknown := map[string]any{"arn": true}
	sens := map[string]any{"password": true}
	var out []AttrChange
	diffValues(&out, "", before, after, unknown, sens, sens)
	got := renderAttrs(out)
	for _, want := range []string{
		`arn: "arn:1" -> (known after apply)`,
		`doc: (same document, other formatting) -> (same document, other formatting)`,
		`password: (sensitive) -> (sensitive)`,
		`policy.Statement[0].Action: "s3:GetObject" -> ["s3:GetObject","s3:PutObject"]`,
		`ports[1]: 443 -> 8443`,
		`tags.Env: "dev" -> "prod"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "name") || strings.Contains(got, "Team") {
		t.Errorf("unchanged values are listed:\n%s", got)
	}
}

// TestParseVirtualTest reads the head plan, keeps errors and warnings of
// both run blocks with their files, and drops what the test's own cleanup
// reports.
func TestParseVirtualTest(t *testing.T) {
	work := "/w"
	lines := []string{
		`{"@level":"info","type":"test_run","test_run":{"run":"base","progress":"complete","status":"pass"}}`,
		`{"@level":"warn","@testrun":"head","type":"diagnostic","diagnostic":{"severity":"warning","summary":"Some objects will no longer be managed by Terraform","detail":"x"}}`,
		`{"@level":"warn","@testrun":"head","type":"diagnostic","diagnostic":{"severity":"warning","summary":"Deprecated attribute","detail":"use y","range":{"filename":"main.tf","start":{"line":3}}}}`,
		`{"@level":"error","@testrun":"base","type":"diagnostic","diagnostic":{"severity":"error","summary":"Invalid reference","range":{"filename":"../../.terrafy-base/envs/prod/net.tf","start":{"line":9}}}}`,
		`{"@level":"info","@testrun":"head","type":"test_plan","test_plan":{"resource_changes":[{"address":"aws_sqs_queue.q","mode":"managed","type":"aws_sqs_queue","change":{"actions":["update"],"before":{"name":"a"},"after":{"name":"b"},"after_unknown":{}}}],"output_changes":{"url":{"actions":["create"],"after":"x"}}}}`,
		`{"@level":"info","type":"test_run","test_run":{"run":"base","progress":"teardown"}}`,
		`{"@level":"error","@testrun":"base","type":"diagnostic","diagnostic":{"severity":"error","summary":"Instance cannot be destroyed"}}`,
		`{"@level":"error","@message":"Terraform left some resources in state after executing x/base, they need to be cleaned up manually."}`,
		`not json`,
	}
	res := parseVirtualTest(strings.Join(lines, "\n"), work, "envs/prod")
	if res.plan == nil || len(res.plan.ResourceChanges) != 1 || res.plan.OutputChanges["url"] == nil {
		t.Fatalf("plan: %+v", res.plan)
	}
	if len(res.warnings) != 1 || res.warnings[0] != "envs/prod/main.tf line 3: Deprecated attribute: use y" {
		t.Errorf("warnings: %q", res.warnings)
	}
	if len(res.errors) != 1 || res.errors[0] != "base version: envs/prod/net.tf (base) line 9: Invalid reference" {
		t.Errorf("errors: %q", res.errors)
	}
}

// TestVirtualPlanBuildAndRender: objects in the order a reviewer needs
// them, the protected destroy flagged, data and outputs apart.
func TestVirtualPlanBuildAndRender(t *testing.T) {
	plan := &tfjson.Plan{
		FormatVersion: "1.2",
		ResourceChanges: []*tfjson.ResourceChange{
			{Address: "aws_sqs_queue.new", Mode: tfjson.ManagedResourceMode, Type: "aws_sqs_queue", Change: &tfjson.Change{Actions: tfjson.Actions{tfjson.ActionCreate}}},
			{Address: "aws_s3_bucket.data", Mode: tfjson.ManagedResourceMode, Type: "aws_s3_bucket", Change: &tfjson.Change{Actions: tfjson.Actions{tfjson.ActionDelete}, Before: map[string]any{"bucket": "data"}}},
			{Address: "module.net.aws_vpc.this", PreviousAddress: "aws_vpc.main", Mode: tfjson.ManagedResourceMode, Type: "aws_vpc", Change: &tfjson.Change{Actions: tfjson.Actions{tfjson.ActionNoop}, Before: map[string]any{}, After: map[string]any{}}},
			{Address: "aws_sqs_queue.old", Mode: tfjson.ManagedResourceMode, Type: "aws_sqs_queue", Change: &tfjson.Change{Actions: tfjson.Actions{"forget"}}},
			{Address: "aws_instance.web", Mode: tfjson.ManagedResourceMode, Type: "aws_instance", Change: &tfjson.Change{Actions: tfjson.Actions{tfjson.ActionUpdate},
				Before: map[string]any{"instance_type": "t3.micro"}, After: map[string]any{"instance_type": "t3.small"}, AfterUnknown: map[string]any{}}},
			{Address: "aws_vpc.unchanged", Mode: tfjson.ManagedResourceMode, Type: "aws_vpc", Change: &tfjson.Change{Actions: tfjson.Actions{tfjson.ActionNoop}}},
		},
		OutputChanges: map[string]*tfjson.Change{
			"terrafy_data_aws_ami__ubuntu": {Actions: tfjson.Actions{tfjson.ActionUpdate}, Before: map[string]any{"owners": []any{"1"}, "id": "x"}, After: map[string]any{"owners": []any{"2"}, "id": "y"}},
			"url":                          {Actions: tfjson.Actions{tfjson.ActionUpdate}, Before: "a", After: "b"},
		},
	}
	schemas := &tfjson.ProviderSchemas{Schemas: map[string]*tfjson.ProviderSchema{"registry.terraform.io/hashicorp/aws": {
		DataSourceSchemas: map[string]*tfjson.Schema{"aws_ami": {Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{
			"owners": {Optional: true, AttributeType: cty.List(cty.String)},
			"id":     {Computed: true, AttributeType: cty.String},
		}}}},
	}}}
	vp := &VirtualPlan{Module: ".", Plan: plan, Analysis: Analyze(plan)}
	vp.build(schemas, map[string]bool{"aws_s3_bucket.data": true})
	var order []string
	for _, o := range vp.Objects {
		order = append(order, o.Action+" "+o.Address)
	}
	if got := strings.Join(order, ", "); got != "delete aws_s3_bucket.data, update aws_instance.web, create aws_sqs_queue.new, forget aws_sqs_queue.old, move module.net.aws_vpc.this" {
		t.Errorf("order: %s", got)
	}
	if vp.Objects[0].Risk != "critical" || !strings.Contains(vp.Objects[0].Notes[0], "prevent_destroy") {
		t.Errorf("protected destroy: %+v", vp.Objects[0])
	}
	if len(vp.Data) != 1 || len(vp.Data[0].Attributes) != 1 || vp.Data[0].Attributes[0].Path != "owners[0]" {
		t.Errorf("data: %+v", vp.Data)
	}
	if len(vp.Outputs) != 1 || vp.Outputs[0].Before != `"a"` || vp.Outputs[0].After != `"b"` {
		t.Errorf("outputs: %+v", vp.Outputs)
	}
	if !vp.Changes() {
		t.Error("the plan changes infrastructure")
	}
	text := vp.Render()
	for _, want := range []string{
		"Plan: 1 to add, 1 to change, 1 to destroy; 1 moved, 1 forgotten.",
		"  - aws_s3_bucket.data [critical]",
		`      instance_type: "t3.micro" → "t3.small"`,
		"  aws_vpc.main → module.net.aws_vpc.this (moved, nothing else changes)",
		"  · aws_sqs_queue.old leaves the state",
		`      owners[0]: "1" → "2"`,
		`  ~ url: "a" → "b"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
}

// TestVirtualPlanNeedsTerraform111: older binaries and OpenTofu are told
// why, before anything runs.
func TestVirtualPlanNeedsTerraform111(t *testing.T) {
	for _, b := range []*Binary{{Name: "terraform", Version: "1.10.5"}, {Name: "tofu", Version: "1.10.0"}} {
		_, err := (&Runner{Bin: b}).VirtualPlan(t.Context(), VirtualPlanOptions{HeadRoot: t.TempDir(), Module: "."})
		if err == nil || !strings.Contains(err.Error(), "Terraform 1.11 or later") {
			t.Errorf("%s: %v", b.Display(), err)
		}
	}
}
