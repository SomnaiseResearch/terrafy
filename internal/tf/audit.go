package tf

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

type Finding struct {
	Rule     string `json:"rule"`
	Severity string `json:"severity"`
	Path     string `json:"path"`
	Line     int    `json:"line"`
	Address  string `json:"address"`
	Message  string `json:"message"`
	Fix      string `json:"fix"`
}

func (f Finding) String() string {
	return fmt.Sprintf("%-6s %s  %s:%d  %s\n         %s %s", strings.ToUpper(f.Severity), f.Rule, f.Path, f.Line, f.Address, f.Message, f.Fix)
}

var (
	secretName = regexp.MustCompile(`(?i)(^|_)(password|passwd|secret|secret_key|api_key|access_key|client_secret|private_key|token|access_token|password_wo|connection_string|credentials)$`)
	secretText = regexp.MustCompile(`(?i)(?:AKIA|ASIA)[A-Z0-9]{16}\b|\b(?:sk-|gh[pousr]_|github_pat_|xox[baprs]-)[a-zA-Z0-9_-]{16,}|(?s:-----BEGIN [^-]*PRIVATE KEY-----.*?-----END [^-]*PRIVATE KEY-----)`)
	assignment = regexp.MustCompile(`(?im)(["']?[\w-]*(?:password(?:_wo)?|passwd|secret(?:_key)?|api[_-]?key|access_key|private_key|token|credentials|connection_string)["']?\s*[:=]\s*)(?:"(?:[^"\\]|\\.)*"|'[^']*'|[^\s,}]+)`)
)

func Redact(s string) string {
	return assignment.ReplaceAllString(secretText.ReplaceAllString(s, "[REDACTED]"), "${1}[REDACTED]")
}

func contains(v cty.Value, match ...string) bool {
	if v == cty.NilVal || !v.IsKnown() || v.IsNull() {
		return false
	}
	if v.CanIterateElements() {
		it := v.ElementIterator()
		for it.Next() {
			_, x := it.Element()
			if contains(x, match...) {
				return true
			}
		}
		return false
	}
	for _, expected := range match {
		if str(v) == expected {
			return true
		}
	}
	return false
}

func world(v cty.Value) bool { return contains(v, "0.0.0.0/0", "::/0", "*", "Internet", "internet") }
func port(v cty.Value) int64 {
	if v == cty.NilVal || v.Type() != cty.Number {
		return -1
	}
	n, _ := v.AsBigFloat().Int64()
	return n
}
func broadIAM(a *hclsyntax.Attribute) bool {
	if a == nil {
		return false
	}
	var obj any
	if call, ok := a.Expr.(*hclsyntax.FunctionCallExpr); ok && call.Name == "jsonencode" && len(call.Args) == 1 {
		v, d := call.Args[0].Value(nil)
		if d.HasErrors() || !v.IsWhollyKnown() {
			return false
		}
		obj = plain(v)
	} else if json.Unmarshal([]byte(str(value(a))), &obj) != nil {
		return false
	}
	return admin(obj)
}
func plain(v cty.Value) any {
	if v.IsNull() {
		return nil
	}
	if v.Type().IsObjectType() || v.Type().IsMapType() {
		m := map[string]any{}
		for k, x := range v.AsValueMap() {
			m[k] = plain(x)
		}
		return m
	}
	if v.CanIterateElements() {
		var list []any
		for _, x := range v.AsValueSlice() {
			list = append(list, plain(x))
		}
		return list
	}
	return str(v)
}
func wildcard(v any) bool {
	if v == "*" {
		return true
	}
	if xs, ok := v.([]any); ok {
		for _, x := range xs {
			if x == "*" {
				return true
			}
		}
	}
	return false
}
func admin(v any) bool {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if admin(e) {
				return true
			}
		}
	case map[string]any:
		if x["Effect"] == "Allow" && wildcard(x["Action"]) && wildcard(x["Resource"]) && x["Condition"] == nil {
			return true
		}
		return admin(x["Statement"])
	}
	return false
}

func Analyze(path string, src []byte) []Finding {
	body, d := Parse(path, src)
	return analyze(path, src, body, d)
}

func analyze(path string, src []byte, body *hclsyntax.Body, d hcl.Diagnostics) []Finding {
	var out []Finding
	addr := ""
	add := func(rule, level string, line int, msg, fix string) {
		out = append(out, Finding{rule, level, path, line, addr, msg, fix})
	}
	for _, diag := range d {
		if diag.Severity != hcl.DiagError {
			continue
		}
		line := 1
		if diag.Subject != nil {
			line = diag.Subject.Start.Line
		}
		add("TF001", "error", line, diag.Summary+".", diag.Detail)
	}
	if d.HasErrors() {
		return out
	}
	for _, b := range body.Blocks {
		addr = address(b)
		line := b.TypeRange.Start.Line
		attrs := b.Body.Attributes
		typ := ""
		if len(b.Labels) > 0 {
			typ = b.Labels[0]
		}
		if b.Type == "variable" {
			if attrs["type"] == nil {
				add("TF101", "low", line, "Variable has no type.", "Specify the expected shape.")
			}
			if secretName.MatchString(typ) {
				if value(attrs["sensitive"]) != cty.True {
					add("SEC02", "medium", line, "Potentially sensitive input is visible.", "Set sensitive = true and review state storage.")
				}
				if str(value(attrs["default"])) != "" {
					add("SEC01", "high", line, "Literal secret default.", "Supply it at runtime.")
				}
			}
		}
		if (b.Type == "variable" || b.Type == "output") && attrs["description"] == nil {
			add("TF102", "low", line, "Missing description.", "Document the module interface.")
		}
		if b.Type == "module" {
			s := str(value(attrs["source"]))
			if s != "" && !strings.HasPrefix(s, ".") && attrs["version"] == nil && !strings.Contains(s, "ref=") && !strings.Contains(s, "version=") {
				add("TF103", "medium", line, "Remote module lacks a version or ref.", "Constrain registry modules or pin a reviewed Git revision.")
			}
		}
		hclsyntax.VisitAll(b.Body, func(node hclsyntax.Node) hcl.Diagnostics {
			switch n := node.(type) {
			case *hclsyntax.Attribute:
				if secretName.MatchString(n.Name) && str(value(n)) != "" {
					add("SEC01", "high", n.NameRange.Start.Line, "Possible hard-coded secret.", "Use a secret input or a supported write-only argument.")
				}
				if n.Name == "policy" && strings.HasPrefix(typ, "aws_") && broadIAM(n) {
					add("AWS03", "high", n.NameRange.Start.Line, "Unconditional IAM wildcard action and resource.", "Limit both to the required operations and ARNs.")
				}
			case *hclsyntax.Block:
				if n.Type == "provisioner" {
					add("SEC03", "medium", n.TypeRange.Start.Line, "Provisioner executes outside Terraform's resource model.", "Prefer a provider resource or image build.")
				}
				if typ == "aws_security_group" && n.Type == "ingress" {
					awsIngress(n.Body, n.TypeRange.Start.Line, add)
				}
			}
			return nil
		})
		if b.Type != "resource" {
			continue
		}
		v := func(k string) cty.Value { return value(attrs[k]) }
		switch typ {
		case "aws_security_group_rule", "aws_vpc_security_group_ingress_rule":
			if typ != "aws_security_group_rule" || str(v("type")) == "ingress" {
				awsIngress(b.Body, line, add)
			}
		case "aws_s3_bucket_acl", "aws_s3_bucket":
			if contains(v("acl"), "public-read", "public-read-write") {
				add("AWS02", "high", line, "Public S3 ACL.", "Use private access and a scoped bucket policy.")
			}
		case "aws_db_instance":
			if v("publicly_accessible") == cty.True {
				add("AWS04", "high", line, "Public database endpoint.", "Place it on a private network.")
			}
			if v("storage_encrypted") == cty.False {
				add("AWS05", "medium", line, "Storage encryption disabled.", "Check replacement impact before enabling encryption.")
			}
		case "azurerm_storage_container":
			if contains(v("container_access_type"), "blob", "container") {
				add("AZ01", "high", line, "Anonymous container access.", "Set container_access_type to private.")
			}
		case "azurerm_network_security_rule":
			if str(v("direction")) == "Inbound" && str(v("access")) == "Allow" && (world(v("source_address_prefix")) || world(v("source_address_prefixes"))) {
				add("AZ02", "medium", line, "Unrestricted inbound source.", "Scope the source to trusted networks.")
			}
		case "google_compute_firewall":
			if str(v("direction")) != "EGRESS" && world(v("source_ranges")) {
				for _, sub := range b.Body.Blocks {
					if sub.Type == "allow" {
						add("GCP01", "medium", line, "Internet-wide ingress rule.", "Narrow the source ranges.")
						break
					}
				}
			}
		}
		if strings.HasPrefix(typ, "google_") && strings.Contains(typ, "_iam_") && (contains(v("member"), "allUsers", "allAuthenticatedUsers") || contains(v("members"), "allUsers", "allAuthenticatedUsers")) {
			add("GCP02", "high", line, "IAM granted to a public principal.", "Bind only intended identities.")
		}
	}
	return out
}

func awsIngress(body *hclsyntax.Body, line int, add func(string, string, int, string, string)) {
	a := body.Attributes
	if !world(value(a["cidr_blocks"])) && !world(value(a["ipv6_cidr_blocks"])) && !world(value(a["cidr_ipv4"])) && !world(value(a["cidr_ipv6"])) {
		return
	}
	lo, hi := port(value(a["from_port"])), port(value(a["to_port"]))
	proto := str(value(a["protocol"]))
	if proto == "" {
		proto = str(value(a["ip_protocol"]))
	}
	if proto == "-1" || proto == "all" || (proto == "tcp" || proto == "6") && lo >= 0 && (lo <= 22 && hi >= 22 || lo <= 3389 && hi >= 3389) {
		add("AWS01", "high", line, "Public ingress includes administrative ports.", "Restrict ingress to trusted CIDRs or use a private management path.")
	} else {
		add("AWS06", "medium", line, "Internet-wide ingress.", "Confirm that the service and port range must be public.")
	}
}
