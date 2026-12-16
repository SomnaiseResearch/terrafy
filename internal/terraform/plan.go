package terraform

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	tfjson "github.com/hashicorp/terraform-json"
)

// PlanOptions configure a plan run.
type PlanOptions struct {
	Vars     map[string]string
	VarFiles []string
	Targets  []string
	Destroy  bool
	Refresh  *bool
	// RefreshOnly detects drift without proposing changes.
	RefreshOnly bool
	// GenerateConfigOut writes configuration for import blocks without code.
	GenerateConfigOut string
	OnOutput          func(string)
	// Env adds environment variables to the plan run.
	Env []string
}

// PlanResult is a plan with its analysis.
type PlanResult struct {
	PlanFile string
	// Workspace is the CLI workspace planned when one was chosen; an apply
	// of the plan uses it too.
	Workspace string
	Plan      *tfjson.Plan
	Analysis  *Analysis
	Output    string
	// StateWarnings say the local state looked like an older copy or one
	// from another history when the plan was made.
	StateWarnings []string
}

// Plan runs terraform plan, saves the plan and reads it back as JSON.
func (r *Runner) Plan(ctx context.Context, dir, outDir string, o PlanOptions) (*PlanResult, error) {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}
	planFile := filepath.Join(outDir, "terrafy.tfplan")
	args := []string{"plan", "-input=false", "-no-color", "-out=" + planFile, "-detailed-exitcode"}
	if o.Destroy {
		args = append(args, "-destroy")
	}
	if o.RefreshOnly {
		args = append(args, "-refresh-only")
	}
	if o.Refresh != nil && !*o.Refresh {
		args = append(args, "-refresh=false")
	}
	for _, t := range o.Targets {
		args = append(args, "-target="+t)
	}
	if o.GenerateConfigOut != "" {
		args = append(args, "-generate-config-out="+o.GenerateConfigOut)
	}
	for _, f := range o.VarFiles {
		args = append(args, "-var-file="+f)
	}
	keys := make([]string, 0, len(o.Vars))
	for k := range o.Vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "-var="+k+"="+o.Vars[k])
	}
	out, err := r.Run(ctx, dir, args, RunOptions{OnOutput: o.OnOutput, Env: o.Env})
	if err != nil {
		return nil, err
	}
	// -detailed-exitcode: 0 no changes, 1 error, 2 changes.
	if out.ExitCode != 0 && out.ExitCode != 2 {
		return &PlanResult{Output: out.Combined()}, fmt.Errorf("plan failed:\n%s", tail(out.Combined(), 6000))
	}
	show, err := r.Run(ctx, dir, []string{"show", "-json", "-no-color", planFile}, RunOptions{Env: o.Env})
	if err != nil {
		return nil, err
	}
	if show.ExitCode != 0 {
		return nil, show.Err()
	}
	var p tfjson.Plan
	if err := json.Unmarshal([]byte(show.Stdout), &p); err != nil {
		return nil, fmt.Errorf("parse plan JSON: %w", err)
	}
	// Keep a copy for scanners that read plans.
	_ = os.WriteFile(filepath.Join(outDir, "terrafy.tfplan.json"), []byte(show.Stdout), 0o600)
	return &PlanResult{PlanFile: planFile, Plan: &p, Analysis: Analyze(&p), Output: out.Combined()}, nil
}

// ReadPlanJSON parses a plan JSON file (from terraform show -json).
func ReadPlanJSON(path string) (*tfjson.Plan, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var p tfjson.Plan
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// Change is one planned resource change.
type Change struct {
	Address         string   `json:"address"`
	PreviousAddress string   `json:"previous_address,omitempty"`
	Type            string   `json:"type"`
	Action          string   `json:"action"` // create, update, replace, delete, read, no-op
	Reason          string   `json:"reason,omitempty"`
	ReplacePaths    []string `json:"replace_paths,omitempty"`
	Importing       bool     `json:"importing,omitempty"`
	Risk            string   `json:"risk"` // critical, high, medium, low
	Notes           []string `json:"notes,omitempty"`
	ChangedKeys     []string `json:"changed_keys,omitempty"`
}

// Analysis summarizes the blast radius of a plan. Its JSON keys are
// lowercase with underscores, like those of Change.
type Analysis struct {
	Create        int      `json:"create"`
	Update        int      `json:"update"`
	Replace       int      `json:"replace"`
	Delete        int      `json:"delete"`
	Read          int      `json:"read"`
	Import        int      `json:"import"`
	Move          int      `json:"move"`
	Changes       []Change `json:"changes"`
	Drift         []Change `json:"drift"`
	Deferred      int      `json:"deferred"`
	MoveHints     []string `json:"move_hints"`
	OutputChanges []string `json:"output_changes"`
	Complete      bool     `json:"complete"`
}

// HasChanges reports whether the plan changes infrastructure.
func (a *Analysis) HasChanges() bool {
	return a.Create+a.Update+a.Replace+a.Delete+a.Import+a.Move > 0
}

func actionOf(acts tfjson.Actions) string {
	switch {
	case acts.Replace():
		return "replace"
	case acts.Create():
		return "create"
	case acts.Delete():
		return "delete"
	case acts.Update():
		return "update"
	case acts.Read():
		return "read"
	}
	return "no-op"
}

// statefulTypes hold data that is lost when the resource is destroyed:
// exact types, and families written with a trailing underscore
// (aws_fsx_). aws_s3_bucket must not match aws_s3_bucket_policy.
var statefulTypes = []string{
	"aws_db_instance", "aws_rds_cluster", "aws_s3_bucket", "aws_s3_object", "aws_dynamodb_table", "aws_dynamodb_table_item",
	"aws_ebs_volume", "aws_ebs_snapshot", "aws_efs_file_system", "aws_kms_key", "aws_elasticache_", "aws_redshift_cluster",
	"aws_docdb_cluster", "aws_neptune_cluster", "aws_opensearch_domain", "aws_elasticsearch_domain", "aws_secretsmanager_secret",
	"aws_backup_vault", "aws_ecr_repository", "aws_msk_cluster", "aws_fsx_", "aws_glacier_vault", "aws_route53_zone",
	"aws_cloudwatch_log_group", "aws_kinesis_stream", "aws_db_snapshot",
	"azurerm_storage_account", "azurerm_storage_container", "azurerm_storage_blob", "azurerm_mssql_server", "azurerm_mssql_database",
	"azurerm_sql_server", "azurerm_sql_database", "azurerm_postgresql_", "azurerm_mysql_", "azurerm_cosmosdb_", "azurerm_key_vault",
	"azurerm_managed_disk", "azurerm_redis_cache", "azurerm_recovery_services_vault", "azurerm_dns_zone",
	"azurerm_log_analytics_workspace", "azurerm_container_registry",
	"google_sql_database", "google_sql_database_instance", "google_storage_bucket", "google_storage_bucket_object",
	"google_bigquery_dataset", "google_bigquery_table", "google_spanner_", "google_bigtable_", "google_compute_disk",
	"google_kms_crypto_key", "google_kms_key_ring", "google_filestore_instance", "google_redis_instance", "google_firestore_",
	"google_dns_managed_zone", "google_secret_manager_secret",
}

// isStateful reports whether destroying a resource type loses data.
func isStateful(typ string) bool {
	for _, t := range statefulTypes {
		if typ == t || (strings.HasSuffix(t, "_") && strings.HasPrefix(typ, t)) {
			return true
		}
	}
	return false
}

var securityTypes = []string{
	"aws_iam_", "aws_security_group", "aws_vpc_security_group", "aws_network_acl", "aws_s3_bucket_policy", "aws_s3_bucket_public_access_block",
	"aws_s3_bucket_acl", "aws_kms_key_policy", "aws_lambda_permission", "aws_organizations_", "aws_wafv2", "aws_cognito",
	"azurerm_role_", "azurerm_network_security", "azurerm_firewall", "azurerm_key_vault_access_policy", "azurerm_user_assigned_identity",
	"google_project_iam", "google_organization_iam", "google_folder_iam", "google_service_account", "google_compute_firewall",
	"google_storage_bucket_iam", "google_kms_crypto_key_iam",
}

func hasPrefixAny(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// Analyze computes the blast radius of a plan.
func Analyze(p *tfjson.Plan) *Analysis {
	a := &Analysis{Complete: p.Complete == nil || *p.Complete}
	var deletes, creates []*tfjson.ResourceChange
	for _, rc := range p.ResourceChanges {
		if rc.Change == nil || rc.Mode == tfjson.DataResourceMode {
			continue
		}
		act := actionOf(rc.Change.Actions)
		moved := rc.PreviousAddress != "" && rc.PreviousAddress != rc.Address
		importing := rc.Change.Importing != nil
		if act == "no-op" && !moved && !importing {
			continue
		}
		c := Change{
			Address:         rc.Address,
			PreviousAddress: rc.PreviousAddress,
			Type:            rc.Type,
			Action:          act,
			Reason:          string(rc.ActionReason),
			Importing:       importing,
			Risk:            "low",
		}
		for _, rp := range rc.Change.ReplacePaths {
			c.ReplacePaths = append(c.ReplacePaths, pathString(rp))
		}
		if act == "update" || act == "replace" {
			c.ChangedKeys = changedKeys(rc.Change.Before, rc.Change.After, rc.Change.AfterUnknown)
		}
		switch act {
		case "create":
			a.Create++
			creates = append(creates, rc)
		case "update":
			a.Update++
		case "replace":
			a.Replace++
		case "delete":
			a.Delete++
			deletes = append(deletes, rc)
		}
		if importing {
			a.Import++
		}
		if moved {
			a.Move++
			c.Notes = append(c.Notes, "moved from "+rc.PreviousAddress)
		}
		assessRisk(&c, rc)
		a.Changes = append(a.Changes, c)
	}
	for _, rc := range p.ResourceDrift {
		if rc.Change == nil {
			continue
		}
		d := Change{Address: rc.Address, Type: rc.Type, Action: actionOf(rc.Change.Actions), Risk: "medium",
			ChangedKeys: changedKeys(rc.Change.Before, rc.Change.After, nil)}
		assessDrift(&d)
		a.Drift = append(a.Drift, d)
	}
	a.Deferred = len(p.DeferredChanges)
	a.MoveHints = moveHints(deletes, creates)
	for name, oc := range p.OutputChanges {
		if oc != nil && actionOf(oc.Actions) != "no-op" {
			a.OutputChanges = append(a.OutputChanges, name)
		}
	}
	sort.Strings(a.OutputChanges)
	rank := map[string]int{"critical": 0, "high": 1, "medium": 2, "low": 3}
	sort.SliceStable(a.Changes, func(i, j int) bool { return rank[a.Changes[i].Risk] < rank[a.Changes[j].Risk] })
	return a
}

// moveHints pairs deletes with creates of the same type: in one plan they
// are often a rename, a move into a module or a switch between count and
// for_each that should be moved blocks. Each create is used once, and a
// delete takes the create whose planned values share the most strings with
// its old values (a queue's name, a bucket's name, a CIDR block), so
// worker[0] pairs with worker["ingest"] when its name ends in ingest.
func moveHints(deletes, creates []*tfjson.ResourceChange) []string {
	movable := map[tfjson.ActionReason]bool{
		tfjson.ActionReasonDeleteBecauseNoResourceConfig: true,
		tfjson.ActionReasonDeleteBecauseNoModule:         true,
		tfjson.ActionReasonDeleteBecauseWrongRepetition:  true,
		tfjson.ActionReasonDeleteBecauseCountIndex:       true,
		tfjson.ActionReasonDeleteBecauseEachKey:          true,
	}
	used := map[int]bool{}
	var hints []string
	for _, d := range deletes {
		if !movable[d.ActionReason] {
			continue
		}
		var before map[string]any
		if d.Change != nil {
			before, _ = d.Change.Before.(map[string]any)
		}
		best, bestScore := -1, -1
		for i, c := range creates {
			if used[i] || c.Type != d.Type {
				continue
			}
			var after map[string]any
			if c.Change != nil {
				after, _ = c.Change.After.(map[string]any)
			}
			if score := sharedStrings(before, after); score > bestScore {
				best, bestScore = i, score
			}
		}
		// Nothing in common is no evidence of a rename, unless this is the
		// only object of its type that goes and the only one that comes.
		if best < 0 || (bestScore == 0 && (countType(deletes, d.Type) > 1 || countType(creates, d.Type) > 1)) {
			continue
		}
		used[best] = true
		hints = append(hints, fmt.Sprintf("moved {\n  from = %s\n  to   = %s\n}", d.Address, creates[best].Address))
	}
	return hints
}

func countType(rcs []*tfjson.ResourceChange, typ string) int {
	n := 0
	for _, rc := range rcs {
		if rc.Type == typ {
			n++
		}
	}
	return n
}

// sharedStrings counts the top-level string values two objects share.
func sharedStrings(a, b map[string]any) int {
	n := 0
	for k, v := range a {
		s, ok := v.(string)
		if !ok || s == "" {
			continue
		}
		if w, ok := b[k].(string); ok && w == s {
			n++
		}
	}
	return n
}

func pathString(p any) string {
	arr, ok := p.([]any)
	if !ok {
		return fmt.Sprint(p)
	}
	var parts []string
	for _, x := range arr {
		switch v := x.(type) {
		case string:
			parts = append(parts, v)
		case float64:
			parts = append(parts, fmt.Sprintf("[%d]", int(v)))
		default:
			parts = append(parts, fmt.Sprint(v))
		}
	}
	return strings.ReplaceAll(strings.Join(parts, "."), ".[", "[")
}

// changedKeys lists top-level attributes whose values differ.
func changedKeys(before, after, unknown any) []string {
	bm, _ := before.(map[string]any)
	am, _ := after.(map[string]any)
	um, _ := unknown.(map[string]any)
	var keys []string
	seen := map[string]bool{}
	for k := range am {
		seen[k] = true
	}
	for k := range bm {
		seen[k] = true
	}
	for k := range seen {
		if k == "id" || k == "tags_all" {
			continue
		}
		if u, ok := um[k]; ok && u == true {
			keys = append(keys, k+" (known after apply)")
			continue
		}
		bj, _ := json.Marshal(bm[k])
		aj, _ := json.Marshal(am[k])
		if string(bj) != string(aj) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

func assessRisk(c *Change, rc *tfjson.ResourceChange) {
	stateful := isStateful(c.Type)
	security := hasPrefixAny(c.Type, securityTypes)
	switch c.Action {
	case "delete", "replace":
		switch {
		case stateful:
			c.Risk = "critical"
			c.Notes = append(c.Notes, "stateful resource: data is lost when it is destroyed")
		case security:
			c.Risk = "high"
		default:
			c.Risk = "medium"
		}
		if c.Action == "replace" && len(c.ReplacePaths) > 0 {
			c.Notes = append(c.Notes, "replaced because of "+strings.Join(c.ReplacePaths, ", "))
		}
		switch rc.ActionReason {
		case tfjson.ActionReasonDeleteBecauseNoResourceConfig:
			c.Notes = append(c.Notes, "removed from configuration; if it was renamed, add a moved block, to stop managing it use a removed block")
		case tfjson.ActionReasonDeleteBecauseCountIndex, tfjson.ActionReasonDeleteBecauseEachKey:
			c.Notes = append(c.Notes, "count or for_each key changed; a moved block can keep the instance")
		case tfjson.ActionReasonDeleteBecauseWrongRepetition:
			c.Notes = append(c.Notes, "count switched to for_each (or back); a moved block per instance keeps it")
		}
	case "update":
		if security {
			c.Risk = "high"
		} else if stateful {
			c.Risk = "medium"
		}
	case "create":
		if security {
			c.Risk = "medium"
		}
	}
	if exposesPublicly(rc) {
		c.Risk = "high"
		c.Notes = append(c.Notes, "opens access to the internet (0.0.0.0/0, public ACL or public flag)")
	}
}

// assessDrift rates a change made outside Terraform: what the next apply
// would undo or recreate.
func assessDrift(c *Change) {
	stateful := isStateful(c.Type)
	security := hasPrefixAny(c.Type, securityTypes)
	switch c.Action {
	case "delete":
		c.Risk = "high"
		c.Notes = append(c.Notes, "deleted outside Terraform: the next apply creates it again")
		if stateful {
			c.Risk = "critical"
			c.Notes = append(c.Notes, "a data store: recreating it does not bring the data back")
		}
	case "update":
		onlyTags := len(c.ChangedKeys) > 0
		sensitive := false
		for _, k := range c.ChangedKeys {
			lk := strings.ToLower(k)
			if lk != "tags" && lk != "tags_all" && !strings.HasPrefix(lk, "tags.") && !strings.HasPrefix(lk, "tags_all.") {
				onlyTags = false
			}
			for _, w := range []string{"policy", "ingress", "egress", "cidr", "public", "acl", "encrypt", "kms", "role", "permission"} {
				if strings.Contains(lk, w) {
					sensitive = true
				}
			}
		}
		switch {
		case security || sensitive:
			c.Risk = "high"
			c.Notes = append(c.Notes, "security settings changed outside Terraform: the next apply reverts them; find out who changed them and why first")
		case onlyTags:
			c.Risk = "low"
			c.Notes = append(c.Notes, "only tags changed outside Terraform")
		default:
			c.Notes = append(c.Notes, "changed outside Terraform: the next apply reverts it unless the configuration adopts the change")
		}
	}
}

// exposesPublicly looks for common public exposure in the planned values.
func exposesPublicly(rc *tfjson.ResourceChange) bool {
	if rc.Change == nil || rc.Change.After == nil {
		return false
	}
	data, _ := json.Marshal(rc.Change.After)
	s := string(data)
	before, _ := json.Marshal(rc.Change.Before)
	after, _ := rc.Change.After.(map[string]any)
	prior, _ := rc.Change.Before.(map[string]any)
	if openInbound(rc.Type, after) && !openInbound(rc.Type, prior) {
		return true
	}
	for _, k := range []string{`"publicly_accessible":true`, `"acl":"public-read"`, `"acl":"public-read-write"`, `"public_network_access_enabled":true`, `"allow_blob_public_access":true`, `"block_public_acls":false`, `"restrict_public_buckets":false`} {
		if strings.Contains(s, k) && !strings.Contains(string(before), k) {
			return true
		}
	}
	return false
}

// openInbound reports whether a firewall resource admits traffic from
// anywhere. Egress to anywhere is the AWS default and opens nothing.
func openInbound(typ string, v map[string]any) bool {
	if v == nil {
		return false
	}
	anywhere := func(x any) bool {
		data, _ := json.Marshal(x)
		t := string(data)
		if strings.HasPrefix(typ, "azurerm_") && (strings.Contains(t, `"*"`) || strings.Contains(t, `"Internet"`)) {
			return true
		}
		return strings.Contains(t, `"0.0.0.0/0"`) || strings.Contains(t, `"::/0"`)
	}
	switch {
	case typ == "aws_security_group", typ == "aws_network_acl", typ == "aws_default_security_group":
		return anywhere(v["ingress"])
	case typ == "aws_security_group_rule":
		return v["type"] == "ingress" && (anywhere(v["cidr_blocks"]) || anywhere(v["ipv6_cidr_blocks"]))
	case typ == "aws_network_acl_rule":
		return v["egress"] != true && anywhere(v["cidr_block"])
	case typ == "aws_vpc_security_group_ingress_rule":
		return anywhere(v["cidr_ipv4"]) || anywhere(v["cidr_ipv6"])
	case typ == "google_compute_firewall":
		return v["direction"] != "EGRESS" && anywhere(v["source_ranges"])
	case typ == "azurerm_network_security_rule":
		return v["direction"] != "Outbound" && (anywhere(v["source_address_prefix"]) || anywhere(v["source_address_prefixes"]))
	case typ == "azurerm_network_security_group":
		rules, _ := v["security_rule"].([]any)
		for _, r := range rules {
			if m, ok := r.(map[string]any); ok && openInbound("azurerm_network_security_rule", m) {
				return true
			}
		}
	}
	return false
}

// Summary renders the analysis for a model.
func (a *Analysis) Summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Plan: %d to create, %d to update, %d to replace, %d to destroy", a.Create, a.Update, a.Replace, a.Delete)
	if a.Import > 0 {
		fmt.Fprintf(&b, ", %d to import", a.Import)
	}
	if a.Move > 0 {
		fmt.Fprintf(&b, ", %d moved", a.Move)
	}
	b.WriteString(".\n")
	if !a.HasChanges() {
		b.WriteString("No infrastructure changes.\n")
	}
	if !a.Complete {
		b.WriteString("The plan is incomplete: some changes are deferred until other resources exist.\n")
	}
	// Rename hints come before the change list: in a large refactor they are
	// what matters, and a long list must not push them out of view.
	if len(a.MoveHints) > 0 {
		b.WriteString("\nPossible renames. If these resources were renamed, add moved blocks instead of destroying and recreating:\n")
		for _, h := range a.MoveHints {
			b.WriteString(h + "\n")
		}
	}
	if len(a.Changes) > 0 {
		b.WriteString("\nChanges (highest risk first):\n")
		for i, c := range a.Changes {
			if i == 80 {
				fmt.Fprintf(&b, "... and %d more\n", len(a.Changes)-80)
				break
			}
			line := fmt.Sprintf("  [%s] %s %s", c.Risk, c.Action, c.Address)
			if c.Importing {
				line += " (import)"
			}
			if len(c.ChangedKeys) > 0 && c.Action != "create" {
				line += "  changes: " + strings.Join(limit(c.ChangedKeys, 8), ", ")
			}
			b.WriteString(line + "\n")
			for _, n := range c.Notes {
				b.WriteString("      " + n + "\n")
			}
		}
	}
	if len(a.Drift) > 0 {
		fmt.Fprintf(&b, "\nDrift: %d resources changed outside Terraform (highest risk first):\n", len(a.Drift))
		drift := append([]Change(nil), a.Drift...)
		rank := map[string]int{"critical": 0, "high": 1, "medium": 2, "low": 3}
		sort.SliceStable(drift, func(i, j int) bool { return rank[drift[i].Risk] < rank[drift[j].Risk] })
		for i, d := range drift {
			if i == 40 {
				fmt.Fprintf(&b, "... and %d more\n", len(drift)-40)
				break
			}
			fmt.Fprintf(&b, "  [%s] %s %s  %s\n", d.Risk, d.Action, d.Address, strings.Join(limit(d.ChangedKeys, 6), ", "))
			for _, n := range d.Notes {
				b.WriteString("      " + n + "\n")
			}
		}
	}
	if len(a.OutputChanges) > 0 {
		fmt.Fprintf(&b, "\nOutputs changing: %s\n", strings.Join(a.OutputChanges, ", "))
	}
	return b.String()
}

func limit(s []string, n int) []string {
	if len(s) <= n {
		return s
	}
	return append(s[:n:n], fmt.Sprintf("+%d more", len(s)-n))
}

// CurrentWorkspace is the CLI workspace terraform uses in dir: TF_WORKSPACE,
// else the one terraform workspace select recorded, else "default".
func CurrentWorkspace(dir string) string {
	if ws := os.Getenv("TF_WORKSPACE"); ws != "" {
		return ws
	}
	if data, err := os.ReadFile(filepath.Join(dir, ".terraform", "environment")); err == nil {
		if ws := strings.TrimSpace(string(data)); ws != "" {
			return ws
		}
	}
	return "default"
}

// LocalWorkspaces lists the workspaces of a module with local state
// (terraform.tfstate.d), besides default.
func LocalWorkspaces(dir string) []string {
	entries, err := os.ReadDir(filepath.Join(dir, "terraform.tfstate.d"))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out
}
