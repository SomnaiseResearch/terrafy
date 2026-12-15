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
	return "Find existing cloud objects with the cloud's CLI (read-only, the user's credentials) and return import blocks for them, " +
		"skipping addresses the module already declares. AWS: name the Terraform resource types (supported: " + strings.Join(AWSImportableTypes(), ", ") + "). " +
		"Azure: name a resource group; its resources are mapped to azurerm types (types narrows them). " +
		"Google Cloud: name a project; Cloud Asset Inventory results are mapped to google types (supported: " + strings.Join(GCPImportableTypes(), ", ") + "). " +
		"Next: write the blocks to imports.tf, run tf_plan with generate_config_out=generated.tf, then clean the generated code until the plan shows only imports."
}
func (ImportDiscoverTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"cloud":{"type":"string","enum":["aws","azure","gcp"],"description":"Default aws"},
"types":{"type":"array","items":{"type":"string"},"description":"Terraform resource types to look for, e.g. [\"aws_s3_bucket\", \"aws_sqs_queue\"]; required for AWS, a filter for Azure"},
"resource_group":{"type":"string","description":"Azure: the resource group to import (required for Azure)"},
"project":{"type":"string","description":"Google Cloud: the project id (default: [cloud.gcp] project)"},
"match":{"type":"string","description":"Regular expression; only objects whose import id matches"},
"region":{"type":"string","description":"AWS region (default: configured or the CLI's)"},
"dir":{"type":"string","description":"Module that will hold the imports (to skip declared addresses)"}},
"additionalProperties":false}`)
}
func (ImportDiscoverTool) Kind() tools.Kind { return tools.KindNetwork }

type importInput struct {
	Cloud         string   `json:"cloud"`
	Types         []string `json:"types"`
	ResourceGroup string   `json:"resource_group"`
	Project       string   `json:"project"`
	Match         string   `json:"match"`
	Region        string   `json:"region"`
	Dir           string   `json:"dir"`
}

func (t ImportDiscoverTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in importInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	cloud := in.Cloud
	if cloud == "" {
		cloud = "aws"
	}
	what := strings.Join(in.Types, ", ")
	if what == "" {
		what = "resources of " + in.ResourceGroup + in.Project
	}
	return tools.Action{Tool: "import_discover", Kind: tools.KindNetwork, Risk: tools.RiskNormal,
		Summary: "list existing " + what, Target: cloud,
		Reasons: []string{"reads the " + cloud + " account with your credentials (list calls only)"}}, nil
}

func (t ImportDiscoverTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in importInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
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
	var targets []ImportTarget
	var skippedNote string
	switch in.Cloud {
	case "", "aws":
		if !t.E.Cfg.Cloud.AWS.Enabled {
			return tools.Errorf("cloud access for AWS is disabled in the configuration ([cloud.aws] enabled = false)")
		}
		if len(in.Types) == 0 {
			return tools.Errorf("types is required for AWS (supported: %s)", strings.Join(AWSImportableTypes(), ", "))
		}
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
		var err error
		if targets, err = DiscoverAWS(ctx, cliEnv, in.Types, match); err != nil {
			return tools.Errorf("%v%s", err, credentialHint(err.Error()))
		}
	case "azure":
		if !t.E.Cfg.Cloud.Azure.Enabled {
			return tools.Errorf("cloud access for Azure is disabled in the configuration ([cloud.azure] enabled = false)")
		}
		if in.ResourceGroup == "" {
			return tools.Errorf("resource_group is required for Azure: import one resource group at a time")
		}
		found, skipped, err := DiscoverAzure(ctx, cliEnv, t.E.Cfg.Cloud.Azure.Subscription, in.ResourceGroup, in.Types, match)
		if err != nil {
			return tools.Errorf("%v%s", err, credentialHint(err.Error()))
		}
		targets = found
		skippedNote = "\n\nAzure notes: az resource list does not return child objects such as subnets, security rules or role assignments; " +
			"list them with az (e.g. az network vnet subnet list) and add their import blocks. The ids keep the casing ARM returns; " +
			"if the provider rejects one (for example serverFarms or dnszones), tf_docs shows the expected format."
		if len(skipped) > 0 {
			var parts []string
			for typ, n := range skipped {
				parts = append(parts, fmt.Sprintf("%s (%d)", typ, n))
			}
			sort.Strings(parts)
			skippedNote += "\n\nNot mapped to a Terraform type, import these by hand (tf_docs shows the import id format; virtual machines map to azurerm_linux_virtual_machine or azurerm_windows_virtual_machine): " + strings.Join(parts, ", ") + "."
		}
	case "gcp", "google":
		if !t.E.Cfg.Cloud.GCP.Enabled {
			return tools.Errorf("cloud access for Google Cloud is disabled in the configuration ([cloud.gcp] enabled = false)")
		}
		project := in.Project
		if project == "" {
			project = t.E.Cfg.Cloud.GCP.Project
		}
		if project == "" {
			return tools.Errorf("project is required for Google Cloud (or set [cloud.gcp] project)")
		}
		found, skipped, err := DiscoverGCP(ctx, cliEnv, project, in.Types, match)
		if err != nil {
			return tools.Errorf("%v%s", err, credentialHint(err.Error()))
		}
		targets = found
		skippedNote = "\n\nGoogle Cloud notes: the ids come from Cloud Asset Inventory, which can lag behind changes by a few minutes. " +
			"Service accounts, IAM bindings and DNS zones are not mapped: add their import blocks by hand (tf_docs shows the id format)."
		if len(skipped) > 0 {
			var parts []string
			for typ, n := range skipped {
				parts = append(parts, fmt.Sprintf("%s (%d)", typ, n))
			}
			sort.Strings(parts)
			skippedNote += "\n\nNot mapped to a Terraform type: " + strings.Join(parts, ", ") + "."
		}
	default:
		return tools.Errorf("cloud must be aws, azure or gcp")
	}
	declared := map[string]bool{}
	if _, m, merr := t.E.ModuleDir(env, in.Dir); merr == nil {
		for _, r := range m.Resources {
			declared[r.Type+"."+r.Name] = true
		}
	}
	blocks, n := ImportBlocks(targets, declared)
	if n == 0 {
		return &tools.Result{Content: "No objects of these types found" + map[bool]string{true: " that match " + in.Match, false: ""}[in.Match != ""] + "." + skippedNote, Summary: "nothing to import"}
	}
	text := fmt.Sprintf("%d object(s) found. Import blocks:\n\n%s"+
		"Write them to imports.tf, then tf_plan with generate_config_out=generated.tf. Terraform writes configuration for each "+
		"import; remove computed and default values, replace hardcoded ids with references, and plan again until it shows only imports.%s", n, blocks, skippedNote)
	return &tools.Result{Content: env.Limit(text), Summary: fmt.Sprintf("%d import block(s)", n)}
}

// azureTypes maps ARM resource types to azurerm resource types. App
// Service sites are mapped by their kind (see azureSiteType).
var azureTypes = map[string]string{
	"microsoft.storage/storageaccounts":                "azurerm_storage_account",
	"microsoft.keyvault/vaults":                        "azurerm_key_vault",
	"microsoft.network/virtualnetworks":                "azurerm_virtual_network",
	"microsoft.network/networksecuritygroups":          "azurerm_network_security_group",
	"microsoft.network/publicipaddresses":              "azurerm_public_ip",
	"microsoft.network/networkinterfaces":              "azurerm_network_interface",
	"microsoft.network/privateendpoints":               "azurerm_private_endpoint",
	"microsoft.network/privatednszones":                "azurerm_private_dns_zone",
	"microsoft.sql/servers":                            "azurerm_mssql_server",
	"microsoft.sql/servers/databases":                  "azurerm_mssql_database",
	"microsoft.dbforpostgresql/flexibleservers":        "azurerm_postgresql_flexible_server",
	"microsoft.web/serverfarms":                        "azurerm_service_plan",
	"microsoft.containerregistry/registries":           "azurerm_container_registry",
	"microsoft.containerservice/managedclusters":       "azurerm_kubernetes_cluster",
	"microsoft.operationalinsights/workspaces":         "azurerm_log_analytics_workspace",
	"microsoft.managedidentity/userassignedidentities": "azurerm_user_assigned_identity",
	"microsoft.insights/components":                    "azurerm_application_insights",
	"microsoft.servicebus/namespaces":                  "azurerm_servicebus_namespace",
	"microsoft.eventhub/namespaces":                    "azurerm_eventhub_namespace",
	"microsoft.documentdb/databaseaccounts":            "azurerm_cosmosdb_account",
	"microsoft.cache/redis":                            "azurerm_redis_cache",
	"microsoft.app/containerapps":                      "azurerm_container_app",
	"microsoft.app/managedenvironments":                "azurerm_container_app_environment",
	"microsoft.compute/disks":                          "azurerm_managed_disk",
	"microsoft.network/applicationgateways":            "azurerm_application_gateway",
	"microsoft.network/loadbalancers":                  "azurerm_lb",
	"microsoft.network/natgateways":                    "azurerm_nat_gateway",
	"microsoft.network/bastionhosts":                   "azurerm_bastion_host",
	"microsoft.network/dnszones":                       "azurerm_dns_zone",
}

// azureSiteType maps an App Service site by its kind.
func azureSiteType(kind string) string {
	k := strings.ToLower(kind)
	linux := strings.Contains(k, "linux")
	switch {
	case strings.Contains(k, "functionapp") && linux:
		return "azurerm_linux_function_app"
	case strings.Contains(k, "functionapp"):
		return "azurerm_windows_function_app"
	case linux:
		return "azurerm_linux_web_app"
	default:
		return "azurerm_windows_web_app"
	}
}

// DiscoverAzure lists the resources of a resource group (or the whole
// subscription) with the Azure CLI, read-only, and maps them to azurerm
// types; types (optional) keeps only those Terraform types. Objects
// without a mapping are returned in skipped by ARM type.
func DiscoverAzure(ctx context.Context, env []string, subscription, resourceGroup string, types []string, match *regexp.Regexp) (targets []ImportTarget, skipped map[string]int, err error) {
	if _, err := exec.LookPath("az"); err != nil {
		return nil, nil, fmt.Errorf("the az CLI is not installed")
	}
	run := func(args ...string) ([]byte, error) {
		cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		full := append(append([]string{}, args...), "-o", "json")
		if subscription != "" {
			full = append(full, "--subscription", subscription)
		}
		cmd := exec.CommandContext(cctx, "az", full...)
		cmd.Env = env
		out, err := cmd.Output()
		if err != nil {
			msg := err.Error()
			if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
				msg = strings.TrimSpace(string(ee.Stderr))
			}
			return nil, fmt.Errorf("az %s: %s", strings.Join(args[:2], " "), oneLine(msg, 300))
		}
		return out, nil
	}
	want := map[string]bool{}
	for _, t := range types {
		want[t] = true
	}
	keep := func(tfType, id string) bool {
		return (len(want) == 0 || want[tfType]) && (match == nil || match.MatchString(id))
	}
	if resourceGroup != "" && keep("azurerm_resource_group", resourceGroup) {
		data, err := run("group", "show", "--name", resourceGroup)
		if err != nil {
			return nil, nil, err
		}
		var g struct{ ID, Name string }
		if err := json.Unmarshal(data, &g); err == nil && g.ID != "" {
			targets = append(targets, ImportTarget{Type: "azurerm_resource_group", Name: g.Name, ID: g.ID})
		}
	}
	args := []string{"resource", "list"}
	if resourceGroup != "" {
		args = append(args, "--resource-group", resourceGroup)
	}
	data, err := run(args...)
	if err != nil {
		return nil, nil, err
	}
	var res []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Type string `json:"type"`
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, nil, fmt.Errorf("az resource list: unexpected output")
	}
	skipped = map[string]int{}
	for _, r := range res {
		armType := strings.ToLower(r.Type)
		tfType := azureTypes[armType]
		if armType == "microsoft.web/sites" {
			tfType = azureSiteType(r.Kind)
		}
		if tfType == "" {
			skipped[r.Type]++
			continue
		}
		if keep(tfType, r.ID) {
			name := r.Name
			if i := strings.LastIndex(name, "/"); i >= 0 {
				name = name[i+1:]
			}
			targets = append(targets, ImportTarget{Type: tfType, Name: name, ID: r.ID})
		}
	}
	return targets, skipped, nil
}

// gcpTypes maps Cloud Asset Inventory asset types to google resource types.
// The import id is the asset name without its service prefix, which these
// resources accept as projects/P/... ids. Types whose asset name is not an
// accepted import id (service accounts carry a unique id, not the email)
// are left out on purpose.
var gcpTypes = map[string]string{
	"storage.googleapis.com/Bucket":              "google_storage_bucket",
	"compute.googleapis.com/Network":             "google_compute_network",
	"compute.googleapis.com/Subnetwork":          "google_compute_subnetwork",
	"compute.googleapis.com/Firewall":            "google_compute_firewall",
	"compute.googleapis.com/Instance":            "google_compute_instance",
	"compute.googleapis.com/Disk":                "google_compute_disk",
	"compute.googleapis.com/Address":             "google_compute_address",
	"compute.googleapis.com/GlobalAddress":       "google_compute_global_address",
	"compute.googleapis.com/Router":              "google_compute_router",
	"container.googleapis.com/Cluster":           "google_container_cluster",
	"sqladmin.googleapis.com/Instance":           "google_sql_database_instance",
	"pubsub.googleapis.com/Topic":                "google_pubsub_topic",
	"pubsub.googleapis.com/Subscription":         "google_pubsub_subscription",
	"run.googleapis.com/Service":                 "google_cloud_run_v2_service",
	"secretmanager.googleapis.com/Secret":        "google_secret_manager_secret",
	"bigquery.googleapis.com/Dataset":            "google_bigquery_dataset",
	"cloudkms.googleapis.com/KeyRing":            "google_kms_key_ring",
	"cloudkms.googleapis.com/CryptoKey":          "google_kms_crypto_key",
	"artifactregistry.googleapis.com/Repository": "google_artifact_registry_repository",
	"redis.googleapis.com/Instance":              "google_redis_instance",
}

var projectNumberPrefix = regexp.MustCompile(`^projects/\d+/`)

// gcpImportID turns a full resource name into an import id.
func gcpImportID(assetType, name, project string) string {
	id := name
	if strings.HasPrefix(id, "//") {
		if i := strings.Index(id[2:], "/"); i >= 0 {
			id = id[2+i+1:]
		}
	}
	if project != "" {
		id = projectNumberPrefix.ReplaceAllString(id, "projects/"+project+"/")
	}
	if assetType == "container.googleapis.com/Cluster" {
		id = strings.Replace(id, "/zones/", "/locations/", 1)
	}
	return id
}

// DiscoverGCP lists the resources of a project with Cloud Asset Inventory
// (read-only) and maps them to google types; types (optional) keeps only
// those Terraform types. Objects without a mapping are returned in skipped
// by asset type.
func DiscoverGCP(ctx context.Context, env []string, project string, types []string, match *regexp.Regexp) (targets []ImportTarget, skipped map[string]int, err error) {
	if _, err := exec.LookPath("gcloud"); err != nil {
		return nil, nil, fmt.Errorf("the gcloud CLI is not installed")
	}
	want := map[string]bool{}
	for _, t := range types {
		want[t] = true
	}
	args := []string{"asset", "search-all-resources", "--scope=projects/" + project, "--format=json"}
	if len(want) > 0 {
		var assetTypes []string
		for at, tf := range gcpTypes {
			if want[tf] {
				assetTypes = append(assetTypes, at)
			}
		}
		if len(assetTypes) == 0 {
			return nil, nil, fmt.Errorf("none of these types is supported for Google Cloud yet (supported: %s)", strings.Join(GCPImportableTypes(), ", "))
		}
		sort.Strings(assetTypes)
		args = append(args, "--asset-types="+strings.Join(assetTypes, ","))
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, "gcloud", args...)
	cmd.Env = env
	data, err := cmd.Output()
	if err != nil {
		msg := err.Error()
		if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
			msg = strings.TrimSpace(string(ee.Stderr))
		}
		if strings.Contains(msg, "cloudasset.googleapis.com") {
			msg += " (enable the API with gcloud services enable cloudasset.googleapis.com)"
		}
		return nil, nil, fmt.Errorf("gcloud asset search-all-resources: %s", oneLine(msg, 400))
	}
	var res []struct {
		Name      string `json:"name"`
		AssetType string `json:"assetType"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, nil, fmt.Errorf("gcloud asset search-all-resources: unexpected output")
	}
	skipped = map[string]int{}
	for _, r := range res {
		tfType := gcpTypes[r.AssetType]
		if tfType == "" {
			skipped[r.AssetType]++
			continue
		}
		if len(want) > 0 && !want[tfType] {
			continue
		}
		id := gcpImportID(r.AssetType, r.Name, project)
		if match != nil && !match.MatchString(id) {
			continue
		}
		targets = append(targets, ImportTarget{Type: tfType, Name: id[strings.LastIndex(id, "/")+1:], ID: id})
	}
	return targets, skipped, nil
}

// GCPImportableTypes lists the google types discovery supports.
func GCPImportableTypes() []string {
	var out []string
	for _, t := range gcpTypes {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}
