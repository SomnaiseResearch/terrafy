package tftools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/sandbox"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

func TestImportBlocksNamesAndSkips(t *testing.T) {
	targets := []ImportTarget{
		{Type: "aws_s3_bucket", Name: "app-logs", ID: "app-logs"},
		{Type: "aws_s3_bucket", Name: "app.logs", ID: "app.logs"},
		{Type: "aws_sqs_queue", Name: "9jobs", ID: "https://sqs/123/9jobs"},
	}
	text, n := ImportBlocks(targets, map[string]bool{"aws_s3_bucket.app_logs": true})
	if n != 3 {
		t.Fatalf("n = %d", n)
	}
	for _, want := range []string{
		"to = aws_s3_bucket.app_logs_2\n  id = \"app-logs\"",
		"to = aws_s3_bucket.app_logs_3\n  id = \"app.logs\"",
		"to = aws_sqs_queue.r_9jobs\n  id = \"https://sqs/123/9jobs\"",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

// TestImportAtScaleInSandbox creates a bucket and a table in Floci with the
// AWS CLI, discovers them, writes import blocks and lets Terraform generate
// their configuration. Needs Docker and the AWS CLI; runs with
// TERRAFY_SANDBOX_IT=1.
func TestImportAtScaleInSandbox(t *testing.T) {
	if os.Getenv("TERRAFY_SANDBOX_IT") == "" {
		t.Skip("set TERRAFY_SANDBOX_IT=1 (needs Docker and the AWS CLI)")
	}
	if _, err := exec.LookPath("aws"); err != nil {
		t.Skip("aws CLI not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	bin, err := terraform.Detect(ctx, "")
	if err != nil || bin == nil {
		t.Skip("terraform not found")
	}
	cache := ""
	if home := os.Getenv("TERRAFY_HOME"); home != "" {
		cache = filepath.Join(home, "cache", "plugins")
	}
	r := &terraform.Runner{Bin: bin, PluginCacheDir: cache, Timeout: 5 * time.Minute}
	eng, err := sandbox.Resolve("floci")
	if err != nil {
		t.Fatal(err)
	}
	err = sandbox.Exclusive(ctx, eng.Name, func() error {
		inst, err := sandbox.Start(ctx, eng, nil)
		if err != nil {
			return err
		}
		awsCLI := func(args ...string) {
			cmd := exec.CommandContext(ctx, "aws", args...)
			cmd.Env = inst.Env()
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("aws %v: %v %s", args, err, out)
			}
		}
		awsCLI("s3api", "create-bucket", "--bucket", "terrafy-import-logs")
		// Not SQS: the provider rejects the emulator's queue URLs as import ids.
		awsCLI("dynamodb", "create-table", "--table-name", "terrafy-import-jobs", "--billing-mode", "PAY_PER_REQUEST",
			"--attribute-definitions", "AttributeName=pk,AttributeType=S", "--key-schema", "AttributeName=pk,KeyType=HASH")
		defer awsCLI("dynamodb", "delete-table", "--table-name", "terrafy-import-jobs")
		defer awsCLI("s3api", "delete-bucket", "--bucket", "terrafy-import-logs")
		targets, err := DiscoverAWS(ctx, inst.Env(), []string{"aws_s3_bucket", "aws_dynamodb_table"}, nil)
		if err != nil {
			return err
		}
		var mine []ImportTarget
		for _, tg := range targets {
			if strings.Contains(tg.ID, "terrafy-import-") {
				mine = append(mine, tg)
			}
		}
		if len(mine) != 2 {
			t.Fatalf("discovered %+v", targets)
		}
		blocks, _ := ImportBlocks(mine, nil)
		dir := t.TempDir()
		main := "terraform {\n  required_providers {\n    aws = {\n      source  = \"hashicorp/aws\"\n      version = \"~> 6.0\"\n    }\n  }\n}\n\n" + blocks
		if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(main), 0o644); err != nil {
			t.Fatal(err)
		}
		gen, err := sandbox.GenerateConfig(ctx, r, inst, dir)
		if err != nil {
			t.Logf("plan: %v", err)
		}
		if gen == nil {
			return err
		}
		g := string(gen)
		for _, want := range []string{`resource "aws_s3_bucket" "terrafy_import_logs"`, `resource "aws_dynamodb_table" "terrafy_import_jobs"`, `"terrafy-import-logs"`} {
			if !strings.Contains(g, want) {
				t.Errorf("generated configuration lacks %q:\n%s", want, g)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A fake az prints a resource group and its resources.
func TestDiscoverAzureWithFakeCLI(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("shell script fake")
	}
	bin := t.TempDir()
	group := `{"id": "/subscriptions/s1/resourceGroups/rg-web", "name": "rg-web"}`
	list := `[
 {"id": "/subscriptions/s1/resourceGroups/rg-web/providers/Microsoft.Storage/storageAccounts/stweb01", "name": "stweb01", "type": "Microsoft.Storage/storageAccounts"},
 {"id": "/subscriptions/s1/resourceGroups/rg-web/providers/Microsoft.Web/sites/api", "name": "api", "type": "Microsoft.Web/sites", "kind": "functionapp,linux"},
 {"id": "/subscriptions/s1/resourceGroups/rg-web/providers/Microsoft.Sql/servers/sql1/databases/appdb", "name": "sql1/appdb", "type": "Microsoft.Sql/servers/databases"},
 {"id": "/subscriptions/s1/resourceGroups/rg-web/providers/Microsoft.Foo/bars/x", "name": "x", "type": "Microsoft.Foo/bars"}
]`
	if err := os.WriteFile(filepath.Join(bin, "group.json"), []byte(group), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "list.json"), []byte(list), 0o644); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\ncase \"$1 $2\" in\n\"group show\") cat " + filepath.Join(bin, "group.json") + ";;\n\"resource list\") cat " + filepath.Join(bin, "list.json") + ";;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "az"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	targets, skipped, err := DiscoverAzure(context.Background(), os.Environ(), "s1", "rg-web", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, tg := range targets {
		got[tg.Type+" "+tg.Name] = tg.ID
	}
	for _, want := range []string{"azurerm_resource_group rg-web", "azurerm_storage_account stweb01", "azurerm_linux_function_app api", "azurerm_mssql_database appdb"} {
		if _, ok := got[want]; !ok {
			t.Errorf("missing %s in %v", want, got)
		}
	}
	if skipped["Microsoft.Foo/bars"] != 1 {
		t.Errorf("skipped %v", skipped)
	}
}

func TestGCPImportID(t *testing.T) {
	cases := []struct{ assetType, name, want string }{
		{"storage.googleapis.com/Bucket", "//storage.googleapis.com/app-logs", "app-logs"},
		{"compute.googleapis.com/Subnetwork", "//compute.googleapis.com/projects/acme/regions/europe-west3/subnetworks/web", "projects/acme/regions/europe-west3/subnetworks/web"},
		{"secretmanager.googleapis.com/Secret", "//secretmanager.googleapis.com/projects/123456789/secrets/db", "projects/acme/secrets/db"},
		{"container.googleapis.com/Cluster", "//container.googleapis.com/projects/acme/zones/europe-west3-a/clusters/gke", "projects/acme/locations/europe-west3-a/clusters/gke"},
	}
	for _, c := range cases {
		if got := gcpImportID(c.assetType, c.name, "acme"); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// A fake gcloud prints Cloud Asset Inventory results.
func TestDiscoverGCPWithFakeCLI(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("shell script fake")
	}
	bin := t.TempDir()
	list := `[
 {"name": "//storage.googleapis.com/acme-logs", "assetType": "storage.googleapis.com/Bucket"},
 {"name": "//pubsub.googleapis.com/projects/acme/topics/orders", "assetType": "pubsub.googleapis.com/Topic"},
 {"name": "//iam.googleapis.com/projects/acme/serviceAccounts/1234", "assetType": "iam.googleapis.com/ServiceAccount"}
]`
	if err := os.WriteFile(filepath.Join(bin, "list.json"), []byte(list), 0o644); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\necho \"$@\" > " + filepath.Join(bin, "args") + "\ncat " + filepath.Join(bin, "list.json") + "\n"
	if err := os.WriteFile(filepath.Join(bin, "gcloud"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	targets, skipped, err := DiscoverGCP(context.Background(), os.Environ(), "acme", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 2 || targets[0].ID != "acme-logs" || targets[1].ID != "projects/acme/topics/orders" || targets[1].Name != "orders" {
		t.Errorf("targets %+v", targets)
	}
	if skipped["iam.googleapis.com/ServiceAccount"] != 1 {
		t.Errorf("skipped %v", skipped)
	}
	if _, _, err := DiscoverGCP(context.Background(), os.Environ(), "acme", []string{"google_pubsub_topic"}, nil); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(filepath.Join(bin, "args"))
	if !strings.Contains(string(args), "--scope=projects/acme") || !strings.Contains(string(args), "--asset-types=pubsub.googleapis.com/Topic") {
		t.Errorf("args %s", args)
	}
}
