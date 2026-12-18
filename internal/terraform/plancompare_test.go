package terraform

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	tfjson "github.com/hashicorp/terraform-json"
)

func planOf(t *testing.T, changes string) *tfjson.Plan {
	t.Helper()
	var p tfjson.Plan
	if err := json.Unmarshal([]byte(`{"format_version":"1.2","resource_changes":`+changes+`}`), &p); err != nil {
		t.Fatal(err)
	}
	return &p
}

func TestComparePlans(t *testing.T) {
	before := planOf(t, `[
{"address":"aws_db_instance.main","type":"aws_db_instance","change":{"actions":["delete","create"],"before":{"engine_version":"15"},"after":{"engine_version":"16","allocated_storage":20},"after_unknown":{"id":true},"replace_paths":[["engine_version"]]}},
{"address":"aws_security_group.web","type":"aws_security_group","change":{"actions":["update"],"before":{},"after":{"ingress":[{"cidr_blocks":["0.0.0.0/0"]}]}}},
{"address":"aws_iam_role.app","type":"aws_iam_role","change":{"actions":["update"],"before":{},"after":{"name":"app"}}},
{"address":"aws_db_instance.replica","type":"aws_db_instance","change":{"actions":["update"],"before":{},"after":{"password":"hunter2-secret-a","master_password":"x"},"after_sensitive":{"password":true}}},
{"address":"aws_s3_bucket.same","type":"aws_s3_bucket","change":{"actions":["update"],"before":{},"after":{"tags":{"a":"b"}}}}
]`)
	after := planOf(t, `[
{"address":"aws_db_instance.main","type":"aws_db_instance","change":{"actions":["update"],"before":{"engine_version":"15"},"after":{"engine_version":"15","allocated_storage":40},"after_unknown":{}}},
{"address":"aws_security_group.web","type":"aws_security_group","change":{"actions":["update"],"before":{},"after":{"ingress":[{"cidr_blocks":["10.0.0.0/8"]}]}}},
{"address":"aws_s3_bucket.logs","type":"aws_s3_bucket","change":{"actions":["create"],"before":null,"after":{"bucket":"logs"}}},
{"address":"aws_db_instance.replica","type":"aws_db_instance","change":{"actions":["update"],"before":{},"after":{"password":"hunter2-secret-b","master_password":"x"},"after_sensitive":{"password":true}}},
{"address":"aws_s3_bucket.same","type":"aws_s3_bucket","change":{"actions":["update"],"before":{},"after":{"tags":{"a":"b"}}}}
]`)
	deltas := ComparePlans(before, after)
	got := FormatPlanDeltas(deltas, "the previous plan", "this one", 10)
	for _, want := range []string{
		"- aws_db_instance.main: replace (destroy before create) in the previous plan, update in this one; replaced in the previous plan because of engine_version\n",
		"- aws_db_instance.replica: update in both; planned values differ: password (sensitive) -> (sensitive, another value)\n",
		"- aws_iam_role.app: update in the previous plan, none in this one\n",
		"- aws_s3_bucket.logs: none in the previous plan, create in this one\n",
		`- aws_security_group.web: update in both; planned values differ: ingress[0].cidr_blocks[0] "0.0.0.0/0" -> "10.0.0.0/8"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	for _, not := range []string{"aws_s3_bucket.same", "hunter2"} {
		if strings.Contains(got, not) {
			t.Errorf("%q in:\n%s", not, got)
		}
	}
	if len(ComparePlans(after, after)) != 0 {
		t.Error("a plan differs from itself")
	}
}

// changeOf is a plan that changes one object.
func changeOf(addr string, actions tfjson.Actions, after, sensitive any) *tfjson.Plan {
	return &tfjson.Plan{ResourceChanges: []*tfjson.ResourceChange{{
		Address: addr,
		Type:    strings.Split(addr, ".")[0],
		Change:  &tfjson.Change{Actions: actions, After: after, AfterSensitive: sensitive},
	}}}
}

func TestComparePlansLongValues(t *testing.T) {
	policy := func(action string) string {
		return `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Resource":"arn:aws:s3:::example-artifacts/*","Action":"s3:` + action + `"}]}`
	}
	euro := strings.Repeat("€", 70)
	script := strings.Repeat("echo configured\n", 5)
	secret := strings.Repeat("hunter2-", 10)
	for _, tc := range []struct {
		name       string
		attr       string
		a, b       string
		sensitive  any
		differ     bool
		want, hide []string
	}{
		{name: "common prefix", attr: "policy", a: policy("GetObject"), b: policy("PutObject"), differ: true, want: []string{"s3:GetObject", "s3:PutObject"}},
		{name: "differs in the middle", attr: "policy", a: policy("Get*"), b: policy("GetObject"), differ: true, want: []string{`s3:Get*\"`, `s3:GetObject\"`}},
		{name: "longer value", attr: "user_data", a: script, b: script + "shutdown -r now", differ: true, want: []string{`configured\n"`, `shutdown -r now"`}},
		{name: "same long value", attr: "policy", a: policy("GetObject"), b: policy("GetObject")},
		{name: "unicode after the cut", attr: "description", a: euro + "a", b: euro + "b", differ: true, want: []string{`€a"`, `€b"`}},
		{name: "unicode at the cut", attr: "description", a: euro, b: strings.Repeat("ü", 70), differ: true, want: []string{`"€€€`, `"üüü`}},
		{name: "same unicode", attr: "description", a: euro, b: euro},
		{name: "changed secret", attr: "password", a: secret + "1", b: secret + "2", sensitive: map[string]any{"password": true}, differ: true,
			want: []string{"password (sensitive) -> (sensitive, another value)"}, hide: []string{"hunter2"}},
		{name: "changed secret by name", attr: "master_password", a: secret + "1", b: secret + "2", differ: true,
			want: []string{"master_password (sensitive) -> (sensitive, another value)"}, hide: []string{"hunter2"}},
		{name: "same secret", attr: "password", a: secret, b: secret, sensitive: map[string]any{"password": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			update := tfjson.Actions{tfjson.ActionUpdate}
			deltas := ComparePlans(
				changeOf("aws_iam_policy.app", update, map[string]any{tc.attr: tc.a}, tc.sensitive),
				changeOf("aws_iam_policy.app", update, map[string]any{tc.attr: tc.b}, tc.sensitive))
			got := FormatPlanDeltas(deltas, "stage", "prod", 10)
			if !tc.differ {
				if len(deltas) != 0 {
					t.Fatalf("the same values differ:\n%s", got)
				}
				return
			}
			if len(deltas) != 1 || len(deltas[0].Attrs) != 1 {
				t.Fatalf("want one differing attribute, got %+v", deltas)
			}
			a := deltas[0].Attrs[0]
			if a.Path != tc.attr || a.Before == a.After {
				t.Errorf("the values must look different: %+v", a)
			}
			for _, s := range []string{a.Before, a.After} {
				if !utf8.ValidString(s) || utf8.RuneCountInString(s) > 66 {
					t.Errorf("preview not valid or too long: %q", s)
				}
			}
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("missing %q in:\n%s", w, got)
				}
			}
			for _, h := range tc.hide {
				if strings.Contains(got, h) {
					t.Errorf("%q in:\n%s", h, got)
				}
			}
		})
	}
}

func TestComparePlansReplaceOrder(t *testing.T) {
	after := map[string]any{"name": "app", "port": 443}
	destroyFirst := changeOf("aws_lb_target_group.app", tfjson.Actions{tfjson.ActionDelete, tfjson.ActionCreate}, after, nil)
	createFirst := changeOf("aws_lb_target_group.app", tfjson.Actions{tfjson.ActionCreate, tfjson.ActionDelete}, after, nil)
	got := FormatPlanDeltas(ComparePlans(destroyFirst, createFirst), "stage", "prod", 10)
	want := "- aws_lb_target_group.app: replace (destroy before create) in stage, replace (create before destroy) in prod\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	for _, p := range []*tfjson.Plan{destroyFirst, createFirst} {
		if d := ComparePlans(p, p); len(d) != 0 {
			t.Errorf("a plan differs from itself: %+v", d)
		}
	}
}
