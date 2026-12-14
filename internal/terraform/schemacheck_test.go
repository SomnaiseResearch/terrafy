package terraform

import (
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	tfjson "github.com/hashicorp/terraform-json"
	"github.com/zclconf/go-cty/cty"
)

func TestAttributesAsBlocksAreAccepted(t *testing.T) {
	rule := cty.Object(map[string]cty.Type{"from_port": cty.Number, "to_port": cty.Number, "protocol": cty.String, "cidr_blocks": cty.List(cty.String)})
	schema := &tfjson.SchemaBlock{
		Attributes: map[string]*tfjson.SchemaAttribute{
			"name":    {AttributeType: cty.String, Optional: true},
			"ingress": {AttributeType: cty.Set(rule), Optional: true, Computed: true},
			"tags":    {AttributeType: cty.Map(cty.String), Optional: true},
		},
	}
	src := `
name = "web"
ingress {
  from_port   = 22
  to_port     = 22
  protocol    = "tcp"
  cidr_block  = ["10.0.0.0/8"]
}
tags {
  Name = "x"
}
`
	f, diags := hclsyntax.ParseConfig([]byte(src), "main.tf", hcl.Pos{Line: 1, Column: 1})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	issues := checkBody("main.tf", "aws_security_group.web", "", f.Body.(*hclsyntax.Body), schema, true)
	var msgs []string
	for _, i := range issues {
		msgs = append(msgs, i.Message)
	}
	all := strings.Join(msgs, "\n")
	if strings.Contains(all, `"ingress" is not a block`) {
		t.Errorf("block syntax for a set of objects was rejected:\n%s", all)
	}
	if !strings.Contains(all, `unsupported argument "cidr_block" in ingress; did you mean cidr_blocks`) {
		t.Errorf("unknown argument inside the block not reported:\n%s", all)
	}
	if !strings.Contains(all, `"tags" is not a block`) {
		t.Errorf("a map attribute written as a block was not reported:\n%s", all)
	}
}
