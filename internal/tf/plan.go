package tf

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

type change struct {
	Address  string
	Previous string `json:"previous_address"`
	Type     string
	Change   struct {
		Actions       []string
		Before, After map[string]any
		Unknown       any `json:"after_unknown"`
	}
}

var indices = regexp.MustCompile(`\["(?:\\.|[^"\\])*"\]`)

func unknown(v any) bool {
	switch a := v.(type) {
	case bool:
		return a
	case map[string]any:
		for _, x := range a {
			if unknown(x) {
				return true
			}
		}
	case []any:
		for _, x := range a {
			if unknown(x) {
				return true
			}
		}
	}
	return false
}

func exposure(typ string, v map[string]any) bool {
	switch typ {
	case "aws_db_instance":
		return v["publicly_accessible"] == true
	case "aws_s3_bucket_acl", "aws_s3_bucket":
		return v["acl"] == "public-read" || v["acl"] == "public-read-write"
	case "azurerm_storage_container":
		return v["container_access_type"] == "blob" || v["container_access_type"] == "container"
	case "aws_security_group_rule":
		if v["type"] != "ingress" {
			return false
		}
	case "aws_vpc_security_group_ingress_rule", "aws_security_group":
	case "google_compute_firewall":
		if v["direction"] == "EGRESS" || v["allow"] == nil {
			return false
		}
	default:
		return false
	}
	for _, key := range []string{"source_ranges", "ingress", "cidr_blocks", "ipv6_cidr_blocks", "cidr_ipv4", "cidr_ipv6"} {
		data, _ := json.Marshal(v[key])
		if bytes.Contains(data, []byte("\"0.0.0.0/0\"")) || bytes.Contains(data, []byte("\"::/0\"")) {
			return true
		}
	}
	return false
}

// ReviewPlan intentionally projects only addresses, change classes and fixed labels.
// Do not return before/after values, output values, free-form reasons or index keys.
func ReviewPlan(r io.Reader) (string, error) {
	const limit = 64 << 20
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return "", err
	}
	if len(raw) > limit {
		return "", errors.New("plan exceeds 64 MiB")
	}
	var plan struct {
		Format   string         `json:"format_version"`
		Changes  []change       `json:"resource_changes"`
		Drift    []change       `json:"resource_drift"`
		Outputs  map[string]any `json:"output_changes"`
		Errored  bool
		Complete *bool
	}
	if json.Unmarshal(raw, &plan) != nil || !strings.HasPrefix(plan.Format, "1.") || plan.Changes == nil && plan.Outputs == nil && plan.Drift == nil {
		return "", errors.New("expected Terraform show -json plan format 1.x")
	}
	var body strings.Builder
	if plan.Errored {
		body.WriteString("WARNING  Planning failed. Results are partial.\n")
	}
	if plan.Complete != nil && !*plan.Complete {
		body.WriteString("WARNING  Incomplete plan. Some changes are deferred.\n")
	}
	create, update, remove, replace, moves := 0, 0, 0, 0, 0
	for _, c := range plan.Changes {
		action := strings.Join(c.Change.Actions, ",")
		label := ""
		switch action {
		case "create":
			create++
			label = "+ create"
		case "update":
			update++
			label = "~ update"
		case "delete":
			remove++
			label = "- DELETE"
		case "delete,create", "create,delete":
			replace++
			label = "± REPLACE (" + action + ")"
		case "forget":
			label = "! forget"
		case "read":
			label = "· read"
		case "no-op":
			if c.Previous == "" {
				continue
			}
			label = "→ move"
		default:
			return "", errors.New("missing or unsupported action in plan")
		}
		if c.Address == "" {
			return "", errors.New("missing resource address")
		}
		fmt.Fprintf(&body, "%s  %s", label, indices.ReplaceAllString(c.Address, "[*]"))
		if c.Previous != "" {
			moves++
			fmt.Fprintf(&body, "  from %s", indices.ReplaceAllString(c.Previous, "[*]"))
		}
		if unknown(c.Change.Unknown) {
			body.WriteString("  (unknown values)")
		}
		if exposure(c.Type, c.Change.After) && !exposure(c.Type, c.Change.Before) {
			body.WriteString("  ! NEW PUBLIC ACCESS")
		}
		body.WriteByte('\n')
	}
	for _, d := range plan.Drift {
		fmt.Fprintf(&body, "! drift  %s\n", indices.ReplaceAllString(d.Address, "[*]"))
	}
	return fmt.Sprintf("%d create · %d update · %d delete · %d replace · %d move · %d drift\n%s", create, update, remove, replace, moves, len(plan.Drift), body.String()), nil
}
