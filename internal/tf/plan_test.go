package tf

import (
	"strings"
	"testing"
)

func TestReviewPlan(t *testing.T) {
	raw := `{"format_version":"1.2","resource_drift":[{"address":"aws_db_instance.legacy"}],"resource_changes":[{"address":"aws_db_instance.db[\"tenantA\"]","type":"aws_db_instance","change":{"actions":["delete","create"],"before":{"password":"secretA"},"after":{"publicly_accessible":true},"after_unknown":{"arn":true}}}]}`
	result, err := ReviewPlan(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"1 replace", "1 drift", "NEW PUBLIC ACCESS", "unknown values", "db[*]"} {
		if !strings.Contains(result, part) {
			t.Fatal(result)
		}
	}
	if strings.Contains(result, "secretA") || strings.Contains(result, "tenantA") {
		t.Fatal(result)
	}
	for _, bad := range []string{"{}", "{", `{"format_version":"2.0","resource_changes":[]}`} {
		if _, err := ReviewPlan(strings.NewReader(bad)); err == nil {
			t.Fatal(bad)
		}
	}
}
