package policy

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestResearchCases(t *testing.T) {
	raw, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		ID       string `json:"check_id"`
		Label    string
		Expected struct {
			Valid  bool
			Score  *int
			Failed []string `json:"failing_criteria"`
		}
		Resources []any
	}
	src := strings.ReplaceAll(string(raw), "EXAMPLE_ACCESS_KEY", "AKIA"+strings.Repeat("X", 16))
	if err := json.Unmarshal([]byte(src), &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) != 331 {
		t.Fatal("incomplete case set")
	}
	e, err := load()
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]control{}
	for _, c := range e.controls {
		byID[c.ID] = c
	}
	seen := map[string]map[bool]bool{}
	for _, tc := range cases {
		t.Run(tc.ID+"/"+tc.Label, func(t *testing.T) {
			r, err := e.evaluate(t.Context(), byID[tc.ID], tc.Resources)
			if err != nil {
				t.Fatal(err)
			}
			exp := tc.Expected
			// Replication suite.py requires a subset of failing criteria.
			if seen[tc.ID] == nil {
				seen[tc.ID] = map[bool]bool{}
			}
			seen[tc.ID][r.Status == "pass"] = true
			for _, required := range exp.Failed {
				if !slices.Contains(r.Criteria, required) {
					t.Errorf("missing required violation %s", required)
				}
			}
			if (r.Status == "pass") != exp.Valid || exp.Score != nil && *exp.Score != r.Score {
				t.Errorf("want valid=%v failed=%v, got %+v", exp.Valid, exp.Failed, r)
			}
		})
	}
	for _, c := range e.controls {
		if len(seen[c.ID]) != 2 {
			t.Errorf("%s missing positive or negative fixture", c.ID)
		}
	}
}

func TestCloudControls(t *testing.T) {
	for _, c := range extra {
		t.Run(c.id, func(t *testing.T) {
			for _, status := range []string{"pass", "fail", "review"} {
				var v any = c.allowed[0]
				if status == "fail" {
					if b, ok := v.(bool); ok {
						v = !b
					} else {
						v = "insecure"
					}
				}
				if status == "review" {
					v = nil
				}
				parts := strings.Split(c.field, ".")
				for i := len(parts) - 1; i >= 0; i-- {
					v = map[string]any{parts[i]: v}
					if i > 0 {
						v = []any{v}
					}
				}
				got := extraChecks(c.typ, v.(map[string]any), nil)
				found := false
				for _, r := range got {
					if r.ID == c.id {
						found = true
						if r.Status != status {
							t.Fatal(status, r)
						}
					}
				}
				if !found {
					t.Fatal("rule not evaluated")
				}
			}
		})
	}
}

func TestPlanSelection(t *testing.T) {
	raw := `{"format_version":"1.2","resource_changes":[
 {"type":"aws_iam_account_password_policy","change":{"actions":["create"],"after":{"minimum_password_length":8,"password_reuse_prevention":24}}},
 {"type":"aws_iam_user_policy","change":{"actions":["delete"],"after":null}},
 {"type":"azurerm_storage_container","change":{"actions":["update"],"after":{"container_access_type":"blob"}}},
 {"type":"google_storage_bucket","change":{"actions":["create"],"after":{"public_access_prevention":"enforced"},"after_unknown":{"public_access_prevention":true}}}
 ]}`
	rs, err := Evaluate(t.Context(), strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	for _, r := range rs {
		found[r.ID] = r.Status
	}
	for id, status := range map[string]string{"2.8": "fail", "2.9": "pass", "AZ.4": "fail", "GCP.1": "review", "HC.1": "pass"} {
		if found[id] != status {
			t.Errorf("%s want %s got %s", id, status, found[id])
		}
	}
	if _, err := Evaluate(t.Context(), strings.NewReader(`{"format_version":"1.2","complete":false,"resource_changes":[]}`)); err == nil {
		t.Fatal("incomplete plan accepted")
	}
}
