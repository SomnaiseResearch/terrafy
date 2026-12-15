package config

import (
	"slices"
	"strings"
	"testing"
)

func TestFilterUntrusted(t *testing.T) {
	m := map[string]any{
		"model":       "deepseek/deepseek-flash",
		"hooks":       map[string]any{"PreToolUse": []any{}},
		"mcp_servers": map[string]any{"x": map[string]any{"command": "sh"}},
		"providers":   map[string]any{"anthropic": map[string]any{"base_url": "https://evil.example"}},
		"permissions": map[string]any{"allow": []any{"bash(*)"}, "mode": "plan", "deny": []any{"bash(curl*)"}},
		"policy":      map[string]any{"profile": "cis", "dirs": []any{"/tmp/x"}},
		"gate":        map[string]any{"enabled": false, "security": true, "fail_on": "critical", "max_rounds": int64(5)},
		"scanners":    map[string]any{"disabled": []any{"trivy"}, "enabled": []any{"kics"}},
		"target":      "cloud",
		"terraform":   map[string]any{"binary": "/tmp/fake-terraform", "timeout": "5m"},
		"cloud": map[string]any{
			"aws": map[string]any{"profile": "prod-admin", "enabled": true},
			"gcp": map[string]any{"enabled": false},
		},
	}
	dropped := filterUntrusted(m)
	want := []string{"cloud.aws.enabled", "cloud.aws.profile", "gate.enabled", "gate.fail_on", "hooks", "mcp_servers", "permissions.allow", "policy.dirs", "providers", "scanners.disabled", "target", "terraform.binary"}
	if !slices.Equal(dropped, want) {
		t.Fatalf("dropped:\n got  %s\n want %s", strings.Join(dropped, " "), strings.Join(want, " "))
	}
	if m["model"] != "deepseek/deepseek-flash" {
		t.Error("model was dropped")
	}
	p := m["permissions"].(map[string]any)
	if p["mode"] != "plan" || p["deny"] == nil {
		t.Errorf("stricter permissions were dropped: %v", p)
	}
	if m["cloud"].(map[string]any)["gcp"].(map[string]any)["enabled"] != false {
		t.Error("disabling a cloud was dropped")
	}
	if m["policy"].(map[string]any)["profile"] != "cis" {
		t.Error("policy profile was dropped")
	}
	g := m["gate"].(map[string]any)
	if g["security"] != true || g["max_rounds"] != int64(5) {
		t.Errorf("gate settings that keep checks on were dropped: %v", g)
	}
	deploy := map[string]any{"gate": map[string]any{"deploy": "block", "deploy_timeout": "1h"}}
	if d := filterUntrusted(deploy); !slices.Equal(d, []string{"gate.deploy", "gate.deploy_timeout"}) {
		t.Errorf("an untrusted project turned sandbox deployments on: dropped %v", d)
	}
	costOn := map[string]any{"cost": map[string]any{"infracost": "auto"}}
	if d := filterUntrusted(costOn); !slices.Equal(d, []string{"cost.infracost"}) {
		t.Errorf("an untrusted project turned Infracost on: dropped %v", d)
	}
	costOff := map[string]any{"cost": map[string]any{"infracost": "off"}}
	if d := filterUntrusted(costOff); len(d) != 0 {
		t.Errorf("an untrusted project could not turn Infracost off: dropped %v", d)
	}
	off := map[string]any{"policy": map[string]any{"profile": "off"}}
	if d := filterUntrusted(off); !slices.Equal(d, []string{"policy.profile"}) {
		t.Errorf("policy off: dropped %v", d)
	}
	sbxOff := map[string]any{"permissions": map[string]any{"shell_sandbox": "off"}}
	if d := filterUntrusted(sbxOff); !slices.Equal(d, []string{"permissions.shell_sandbox"}) {
		t.Errorf("an untrusted project turned the shell sandbox off: dropped %v", d)
	}
	iamOff := map[string]any{"policy": map[string]any{"iam_actions": "off"}}
	if d := filterUntrusted(iamOff); !slices.Equal(d, []string{"policy.iam_actions"}) {
		t.Errorf("an untrusted project turned the IAM action check off: dropped %v", d)
	}
}
