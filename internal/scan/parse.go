package scan

import (
	"encoding/json"
	"fmt"
)

type object = map[string]any

func field(o object, k string) string { s, _ := o[k].(string); return s }
func number(o object, k string) int   { n, _ := o[k].(float64); return int(n) }
func child(o object, k string) object { m, _ := o[k].(object); return m }
func list(o object, k string) []any   { a, _ := o[k].([]any); return a }

// Each adapter deliberately selects fields rather than forwarding arbitrary
// report content. Some tools include source lines, full expressions or secrets.
func parse(name string, raw []byte) ([]Issue, error) {
	invalid := fmt.Errorf("incomplete or unsupported %s report", name)
	var payload any
	if json.Unmarshal(raw, &payload) != nil {
		return nil, invalid
	}
	root, _ := payload.(object)
	var issues []Issue
	add := func(rule, level, file string, line int, msg string) {
		issues = append(issues, Issue{rule, level, file, line, msg})
	}
	switch name {
	case "tflint":
		if list(root, "issues") == nil || len(list(root, "errors")) > 0 {
			return nil, invalid
		}
		for _, v := range list(root, "issues") {
			i, _ := v.(object)
			rule, where := child(i, "rule"), child(i, "range")
			add(field(rule, "name"), field(rule, "severity"), field(where, "filename"), number(child(where, "start"), "line"), field(i, "message"))
		}
	case "trivy":
		if len(list(root, "Results")) == 0 {
			return nil, invalid
		}
		for _, v := range list(root, "Results") {
			item, _ := v.(object)
			for _, entry := range list(item, "Misconfigurations") {
				i, _ := entry.(object)
				add(field(i, "ID"), field(i, "Severity"), field(item, "Target"), number(child(i, "CauseMetadata"), "StartLine"), field(i, "Title"))
			}
		}
	case "checkov":
		summary := child(root, "summary")
		if summary == nil {
			summary = root
		}
		if summary["failed"] == nil || number(summary, "parsing_errors") != 0 {
			return nil, invalid
		}
		if summary["resource_count"] != nil && number(summary, "resource_count") == 0 && number(summary, "failed") == 0 && number(summary, "passed") == 0 {
			return nil, errNoRules
		}
		for _, v := range list(child(root, "results"), "failed_checks") {
			i, _ := v.(object)
			var start float64
			if lines := list(i, "file_line_range"); len(lines) > 0 {
				start, _ = lines[0].(float64)
			}
			add(field(i, "check_id"), field(i, "severity"), field(i, "file_path"), int(start), field(i, "check_name"))
		}
		if len(issues) != number(summary, "failed") {
			return nil, invalid
		}
	case "tfsec":
		if list(root, "results") == nil {
			return nil, invalid
		}
		for _, v := range list(root, "results") {
			i, _ := v.(object)
			where := child(i, "location")
			add(field(i, "rule_id"), field(i, "severity"), field(where, "filename"), number(where, "start_line"), field(i, "rule_description"))
		}
	case "terrascan":
		data := child(root, "results")
		if child(data, "scan_summary") == nil || len(list(data, "errors")) > 0 || len(list(data, "scan_errors")) > 0 {
			return nil, invalid
		}
		if summary := child(data, "scan_summary"); summary["policies_validated"] != nil && number(summary, "policies_validated") == 0 && len(list(data, "violations")) == 0 {
			return nil, errNoRules
		}
		for _, v := range list(data, "violations") {
			i, _ := v.(object)
			add(field(i, "rule_id"), field(i, "severity"), field(i, "file"), number(i, "line"), field(i, "description"))
		}
		if number(child(data, "scan_summary"), "violated_policies") > len(issues) {
			return nil, invalid
		}
	case "kics":
		if number(root, "files_parsed") == 0 || number(root, "queries_total") == 0 || number(root, "files_failed_to_scan")+number(root, "queries_failed_to_execute") > 0 {
			return nil, invalid
		}
		for _, v := range list(root, "queries") {
			i, _ := v.(object)
			for _, entry := range list(i, "files") {
				f, _ := entry.(object)
				add(field(i, "query_id"), field(i, "severity"), field(f, "file_name"), number(f, "line"), field(i, "query_name"))
			}
		}
		if len(issues) != number(root, "total_counter") {
			return nil, invalid
		}
	case "gitleaks":
		leaks, ok := payload.([]any)
		if !ok {
			return nil, invalid
		}
		for _, v := range leaks {
			i, _ := v.(object)
			add(field(i, "RuleID"), "high", field(i, "File"), number(i, "StartLine"), "Possible secret. Remove it and review rotation.")
		}
	case "conftest":
		files, ok := payload.([]any)
		if !ok || len(files) == 0 {
			return nil, invalid
		}
		for _, v := range files {
			i, _ := v.(object)
			if i["successes"] == nil || len(list(i, "exceptions")) > 0 {
				return nil, invalid
			}
			for _, group := range []string{"failures", "warnings"} {
				for _, entry := range list(i, group) {
					f, _ := entry.(object)
					level := "high"
					if group == "warnings" {
						level = "medium"
					}
					add(field(child(f, "metadata"), "query"), level, field(i, "filename"), 0, field(f, "msg"))
				}
			}
		}
	default:
		return nil, invalid
	}
	for _, issue := range issues {
		if issue.Rule == "" || issue.Message == "" {
			return nil, invalid
		}
	}
	return issues, nil
}
