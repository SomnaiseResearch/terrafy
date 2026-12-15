package tftools

import (
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

func TestCloudCommands(t *testing.T) {
	cfg := config.Defaults()
	cfg.Cloud.AWS.Profile = "readonly"
	cfg.Cloud.GCP.Project = "my-proj"
	tool := CloudTool{E: &Engine{Cfg: cfg}}
	cases := []struct {
		in   cloudInput
		want string
	}{
		{cloudInput{Cloud: "aws", Op: "identity"}, "aws sts get-caller-identity --output json --profile readonly"},
		{cloudInput{Cloud: "aws", Op: "inventory", Type: "AWS::EC2::VPC", Region: "eu-central-1"}, "aws cloudcontrol list-resources --type-name AWS::EC2::VPC --output json --region eu-central-1 --profile readonly"},
		{cloudInput{Cloud: "azure", Op: "inventory", Scope: "rg-app"}, "az resource list -o json --resource-group rg-app"},
		{cloudInput{Cloud: "gcp", Op: "inventory"}, "gcloud asset search-all-resources --scope=projects/my-proj --format=json"},
	}
	for _, c := range cases {
		argv, err := tool.command(c.in)
		if err != nil {
			t.Fatalf("%+v: %v", c.in, err)
		}
		if got := strings.Join(argv, " "); got != c.want {
			t.Errorf("got  %s\nwant %s", got, c.want)
		}
	}
	// Injection attempts and disabled clouds are refused.
	for _, in := range []cloudInput{
		{Cloud: "aws", Op: "describe", Type: "AWS::S3::Bucket", ID: "x; rm -rf ~"},
		{Cloud: "azure", Op: "inventory", Scope: "$(id)"},
		{Cloud: "aws", Op: "delete"},
	} {
		if _, err := tool.command(in); err == nil {
			t.Errorf("%+v: expected an error", in)
		}
	}
	cfg.Cloud.Azure.Enabled = false
	if _, err := tool.command(cloudInput{Cloud: "azure", Op: "identity"}); err == nil {
		t.Error("disabled Azure: expected an error")
	}
}

func TestProviderVersionsText(t *testing.T) {
	vs := []terraform.ProviderVersion{{Version: "7.0.0-beta1"}, {Version: "6.27.0"}, {Version: "6.26.1"}, {Version: "5.100.0"}, {Version: "5.99.0"}, {Version: "4.67.0"}}
	got := providerVersionsText("hashicorp/aws", vs)
	for _, want := range []string{"latest 6.27.0.", "Latest per major version: 6.27.0, 5.100.0, 4.67.0.", `"~> 6.27"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
}
