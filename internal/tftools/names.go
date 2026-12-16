package tftools

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/policy"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// NamesTool checks globally unique names before an apply fails on them.
type NamesTool struct{ E *Engine }

func (NamesTool) Name() string { return "tf_names" }
func (NamesTool) Description() string {
	return "Check the globally unique names the code gives (S3 and Google Cloud Storage buckets, Azure storage accounts, key " +
		"vaults, container registries and web apps, Cognito domain prefixes) before an apply fails with \"already exists\": " +
		"through the public endpoints and DNS, without credentials. Names are worked out with the environment's variable " +
		"files; a name the project's own local state holds counts as its own. Run it before creating such resources."
}
func (NamesTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string","description":"Root module; default every root module"},
"workspace":{"type":"string","description":"Workspace whose variable files to use; default the selected one"}},
"additionalProperties":false}`)
}
func (NamesTool) Kind() tools.Kind { return tools.KindNetwork }
func (NamesTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	return tools.Action{Tool: "tf_names", Kind: tools.KindNetwork, Risk: tools.RiskNormal, Summary: "Check global names", RuleHint: "tf_names",
		Reasons: []string{"sends the bucket, account and vault names in the code to AWS, Google and Azure endpoints and to DNS"}}, nil
}

// globalName is a name the cloud keeps unique across all customers.
type globalName struct {
	address, typ, attr string
	name               string // empty when not known statically
	region             string
}

// globalNameAttrs are the arguments that hold globally unique names.
var globalNameAttrs = map[string]string{
	"aws_s3_bucket":                "bucket",
	"google_storage_bucket":        "name",
	"azurerm_storage_account":      "name",
	"azurerm_key_vault":            "name",
	"azurerm_container_registry":   "name",
	"azurerm_linux_web_app":        "name",
	"azurerm_windows_web_app":      "name",
	"azurerm_linux_function_app":   "name",
	"azurerm_windows_function_app": "name",
	"aws_cognito_user_pool_domain": "domain",
}

type nameVerdict struct {
	n      globalName
	status string // free, taken, ours, unknown, unchecked
	detail string
}

func (t NamesTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in struct {
		Dir       string `json:"dir"`
		Workspace string `json:"workspace"`
	}
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	var dirs []string
	if in.Dir != "" {
		abs, inside := env.Resolve(in.Dir)
		if !inside {
			return tools.Errorf("%s is outside the project", in.Dir)
		}
		dirs = append(dirs, abs)
	} else {
		for _, m := range t.E.Workspace().Modules {
			if m.Root {
				dirs = append(dirs, m.Dir)
			}
		}
	}
	var verdicts []nameVerdict
	for _, dir := range dirs {
		workspace := in.Workspace
		if workspace == "" {
			workspace = terraform.CurrentWorkspace(dir)
		}
		values, _ := terraform.VariableValues(dir, terraform.WorkspaceVarFiles(dir, workspace))
		pin, err := policy.FromConfigWithValues(dir, values)
		if err != nil {
			continue
		}
		ours := t.namesInState(ctx, dir, workspace)
		region := providerRegion(pin)
		for _, r := range pin.Resources {
			attr, ok := globalNameAttrs[r.Type]
			if !ok || r.Mode != "managed" {
				continue
			}
			if r.Type == "aws_cognito_user_pool_domain" && r.Values["certificate_arn"] != nil {
				continue // a custom domain, not a prefix of amazoncognito.com
			}
			gn := globalName{address: rootName(env.Rel(dir)) + ": " + r.Address, typ: r.Type, attr: attr, region: region}
			if v, ok := r.Values[attr].(string); ok && v != "" && !contains(r.Unknown, attr) {
				gn.name = v
			}
			if gn.name != "" && ours[r.Type+"|"+gn.name] {
				verdicts = append(verdicts, nameVerdict{gn, "ours", "the project's state holds it"})
				continue
			}
			verdicts = append(verdicts, nameVerdict{n: gn})
		}
	}
	if len(verdicts) == 0 {
		return &tools.Result{Content: "The code gives no globally unique name (buckets, storage accounts, key vaults, registries, web apps, Cognito domains).", Summary: "no global names"}
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for i := range verdicts {
		if verdicts[i].status != "" {
			continue
		}
		if verdicts[i].n.name == "" {
			verdicts[i].status, verdicts[i].detail = "unknown", "the name is not known before plan (it comes from an object or a value Terrafy cannot read)"
			continue
		}
		wg.Add(1)
		go func(v *nameVerdict) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			v.status, v.detail = checkGlobalName(ctx, v.n)
		}(&verdicts[i])
	}
	wg.Wait()
	sort.SliceStable(verdicts, func(i, j int) bool { return statusRank[verdicts[i].status] < statusRank[verdicts[j].status] })
	var b strings.Builder
	taken := 0
	for _, v := range verdicts {
		name := v.n.name
		if name == "" {
			name = "(unknown)"
		}
		fmt.Fprintf(&b, "%s: %s %q: %s", strings.ToUpper(v.status), v.n.address, name, v.detail)
		b.WriteString("\n")
		if v.status == "taken" {
			taken++
		}
	}
	if taken > 0 {
		b.WriteString("Choose other names for the taken ones (a project or account prefix, or bucket_prefix for S3) before anyone applies: creating them fails.")
	}
	return &tools.Result{Content: env.Limit(strings.TrimSpace(b.String())), Summary: fmt.Sprintf("%d of %d global names taken", taken, len(verdicts))}
}

var statusRank = map[string]int{"taken": 0, "unknown": 1, "unchecked": 2, "free": 3, "ours": 4}

// checkGlobalName asks the public endpoint or DNS whether a name exists.
func checkGlobalName(ctx context.Context, n globalName) (string, string) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	switch n.typ {
	case "aws_s3_bucket":
		return httpExists(ctx, "https://"+n.name+".s3.amazonaws.com/", "S3")
	case "google_storage_bucket":
		return httpExists(ctx, "https://storage.googleapis.com/"+n.name, "Cloud Storage")
	case "azurerm_storage_account":
		return dnsExists(ctx, n.name+".blob.core.windows.net")
	case "azurerm_key_vault":
		return dnsExists(ctx, n.name+".vault.azure.net")
	case "azurerm_container_registry":
		return dnsExists(ctx, strings.ToLower(n.name)+".azurecr.io")
	case "azurerm_linux_web_app", "azurerm_windows_web_app", "azurerm_linux_function_app", "azurerm_windows_function_app":
		return dnsExists(ctx, n.name+".azurewebsites.net")
	case "aws_cognito_user_pool_domain":
		if n.region == "" {
			return "unchecked", "the provider's region is not known, and Cognito domain prefixes are unique per region"
		}
		return dnsExists(ctx, n.name+".auth."+n.region+".amazoncognito.com")
	}
	return "unchecked", ""
}

// httpExists reads a storage endpoint: 404 means nobody owns the name,
// 403, 301 and 200 that somebody does.
func httpExists(ctx context.Context, url, service string) (string, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return "unchecked", err.Error()
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return "unchecked", service + " did not answer: " + oneLine(err.Error(), 120)
	}
	res.Body.Close()
	switch res.StatusCode {
	case http.StatusNotFound:
		return "free", "nobody owns it"
	case http.StatusForbidden, http.StatusOK, http.StatusMovedPermanently, http.StatusTemporaryRedirect:
		return "taken", fmt.Sprintf("it exists in %s (HTTP %d) and the project's state does not hold it", service, res.StatusCode)
	}
	return "unchecked", fmt.Sprintf("%s answered HTTP %d", service, res.StatusCode)
}

// dnsExists resolves a name: an answer means the name is in use.
func dnsExists(ctx context.Context, host string) (string, string) {
	addrs, err := net.DefaultResolver.LookupHost(ctx, host)
	if err == nil && len(addrs) > 0 {
		return "taken", host + " resolves, and the project's state does not hold the name"
	}
	if dnsErr, ok := err.(*net.DNSError); ok && dnsErr.IsNotFound {
		return "free", host + " does not resolve"
	}
	if err != nil {
		return "unchecked", "DNS did not answer: " + oneLine(err.Error(), 120)
	}
	return "free", host + " does not resolve"
}

// namesInState are the names of objects the root module's local state
// holds, by type: those are the project's own.
func (t NamesTool) namesInState(ctx context.Context, dir, workspace string) map[string]bool {
	out := map[string]bool{}
	path, cleanup, _ := QueryTool(t).stateOf(ctx, dir, false, workspace)
	defer cleanup()
	if path == "" {
		return out
	}
	objs, err := terraform.DeployedObjects(path)
	if err != nil {
		return out
	}
	for _, o := range objs {
		if attr, ok := globalNameAttrs[o.Type]; ok {
			if v, ok := o.Values[attr].(string); ok {
				out[o.Type+"|"+v] = true
			}
		}
	}
	return out
}

// providerRegion is the region of the module's AWS provider when it is a
// literal.
func providerRegion(in *policy.Input) string {
	for _, p := range in.Providers {
		if p.Name != "aws" {
			continue
		}
		if r, ok := p.Values["region"].(string); ok {
			return r
		}
	}
	return ""
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
