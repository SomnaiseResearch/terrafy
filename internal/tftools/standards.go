package tftools

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/policy"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// standardsFindings checks the resources of a module (those in files, all
// when files is empty) against the team standards: the required tags
// (labels on Google Cloud) on every resource whose schema takes them, and
// the allowed regions. Values that are not known statically (var.tags)
// are not judged.
func (g *Gate) standardsFindings(ctx context.Context, dir string, m *terraform.Module, files []string) []gateFinding {
	std := g.E.Cfg.Standards
	if len(std.RequiredTags) == 0 && len(std.AllowedRegions) == 0 {
		return nil
	}
	in, err := policy.FromConfig(dir)
	if err != nil {
		return nil
	}
	loaded := g.E.SchemasFor(ctx, m)
	hasAttr := func(resourceType, attr string) (bool, bool) {
		for _, l := range loaded {
			if l.Schema == nil {
				continue
			}
			if rs, ok := l.Schema.ResourceSchemas[resourceType]; ok && rs.Block != nil {
				_, has := rs.Block.Attributes[attr]
				return has, true
			}
		}
		return false, false
	}
	// A child module's resources get the default tags of the root
	// modules that call it: only the tags every caller sets count.
	inherited := g.inheritedDefaults(dir, in)
	scope := map[string]bool{}
	for _, f := range files {
		scope[filepath.Base(f)] = true
	}
	var out []gateFinding
	for _, msg := range checkStandards(in, std, hasAttr, inherited, scope) {
		out = append(out, gateFinding{true, "standards: " + msg})
	}
	return out
}

// inheritedDefaults returns the default tag and label keys a module's
// resources get: its own provider blocks', or, for a child module, those
// every root module that calls it sets.
func (g *Gate) inheritedDefaults(dir string, in *policy.Input) map[string]map[string]bool {
	own := defaultKeys(in)
	if len(in.Providers) > 0 {
		return own
	}
	ws, err := terraform.Scan(g.E.Root)
	if err != nil {
		return own
	}
	abs, _ := filepath.Abs(dir)
	var common map[string]map[string]bool
	for _, root := range ws.AffectedRoots([]string{abs}) {
		if root == abs {
			continue
		}
		rin, err := policy.FromConfig(root)
		if err != nil {
			continue
		}
		keys := defaultKeys(rin)
		if common == nil {
			common = keys
			continue
		}
		for prov, set := range common {
			for k := range set {
				if !keys[prov][k] {
					delete(set, k)
				}
			}
		}
	}
	for prov, set := range common {
		for k := range set {
			own[prov][k] = true
		}
	}
	return own
}

// defaultKeys reads the keys of the AWS provider's default_tags and the
// Google provider's default_labels, by provider ("aws", "google").
func defaultKeys(in *policy.Input) map[string]map[string]bool {
	keys := map[string]map[string]bool{"aws": {}, "google": {}}
	for _, p := range in.Providers {
		switch p.Name {
		case "aws":
			for _, block := range blocks(p.Values["default_tags"]) {
				for k := range asMap(block["tags"]) {
					keys["aws"][k] = true
				}
			}
		case "google", "google-beta":
			for k := range asMap(p.Values["default_labels"]) {
				keys["google"][k] = true
			}
		}
	}
	return keys
}

// providerOf is the provider whose defaults a resource type gets.
func providerOf(resourceType string) string {
	switch {
	case strings.HasPrefix(resourceType, "aws_"):
		return "aws"
	case strings.HasPrefix(resourceType, "google_"):
		return "google"
	}
	return ""
}

// checkStandards is the check itself: hasAttr reports whether a resource
// type takes an attribute (and whether its schema is known), inherited
// are tag keys the providers add, scope limits it to files.
func checkStandards(in *policy.Input, std config.Standards, hasAttr func(string, string) (bool, bool), inherited map[string]map[string]bool, scope map[string]bool) []string {
	var out []string
	allowed := map[string]bool{}
	for _, r := range std.AllowedRegions {
		allowed[normRegion(r)] = true
	}
	regionOK := func(v any) (string, bool) {
		s, ok := v.(string)
		if !ok || s == "" || len(allowed) == 0 {
			return "", true
		}
		n := normRegion(s)
		if allowed[n] || allowed[zoneRE.ReplaceAllString(n, "")] {
			return s, true
		}
		return s, false
	}
	for _, p := range in.Providers {
		if len(scope) > 0 && !scope[p.File] {
			continue
		}
		if v, ok := regionOK(p.Values["region"]); !ok {
			out = append(out, fmt.Sprintf("%s:%d: provider %s uses region %s, which the team standards do not allow (allowed: %s).", p.File, p.Line, p.Name, v, strings.Join(std.AllowedRegions, ", ")))
		}
	}
	for _, r := range in.Resources {
		if r.Mode != "managed" || (len(scope) > 0 && !scope[r.File]) {
			continue
		}
		for _, attr := range []string{"region", "location"} {
			if v, ok := regionOK(r.Values[attr]); !ok {
				out = append(out, fmt.Sprintf("%s:%d: %s uses %s %s, which the team standards do not allow (allowed: %s).", r.File, r.Line, r.Address, attr, v, strings.Join(std.AllowedRegions, ", ")))
			}
		}
		if len(std.RequiredTags) == 0 {
			continue
		}
		attr := "tags"
		if strings.HasPrefix(r.Type, "google_") {
			attr = "labels"
		}
		if has, known := hasAttr(r.Type, attr); !known || !has || slicesContains(r.Unknown, attr) {
			continue
		}
		have := map[string]bool{}
		for k := range inherited[providerOf(r.Type)] {
			have[k] = true
		}
		for k := range asMap(r.Values[attr]) {
			have[k] = true
		}
		var missing []string
		for _, k := range std.RequiredTags {
			if !have[k] {
				missing = append(missing, k)
			}
		}
		if len(missing) > 0 {
			where := "its " + attr
			if attr == "tags" && strings.HasPrefix(r.Type, "aws_") {
				where += " or the provider's default_tags"
			}
			if attr == "labels" {
				where += " or the provider's default_labels"
			}
			out = append(out, fmt.Sprintf("%s:%d: %s lacks the %s %s that the team standards require; add them to %s.", r.File, r.Line, r.Address, attr, strings.Join(missing, ", "), where))
		}
	}
	sort.Strings(out)
	return out
}

// zoneRE matches the zone suffix of a Google Cloud zone (europe-west3-a).
var zoneRE = regexp.MustCompile(`-[a-z]$`)

// normRegion lets "West Europe" and "westeurope" match.
func normRegion(s string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), " ", ""))
}

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func blocks(v any) []map[string]any {
	switch t := v.(type) {
	case map[string]any:
		return []map[string]any{t}
	case []any:
		var out []map[string]any
		for _, e := range t {
			if m, ok := e.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

func slicesContains(list []string, s string) bool {
	for _, e := range list {
		if e == s {
			return true
		}
	}
	return false
}

// StandardsLines describes the team standards for the system prompt.
func StandardsLines(std config.Standards) []string {
	var out []string
	if len(std.RequiredTags) > 0 {
		out = append(out, "Every resource that takes tags (labels on Google Cloud) carries the tags "+strings.Join(std.RequiredTags, ", ")+
			"; on AWS prefer the provider's default_tags, on Google Cloud default_labels.")
	}
	if len(std.AllowedRegions) > 0 {
		out = append(out, "Only these regions and locations are allowed: "+strings.Join(std.AllowedRegions, ", ")+".")
	}
	return out
}
