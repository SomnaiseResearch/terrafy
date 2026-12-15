package terraform

import (
	"strings"
	"testing"
)

func TestAssessDrift(t *testing.T) {
	for _, c := range []struct {
		change Change
		risk   string
		note   string
	}{
		{Change{Type: "aws_db_instance", Action: "delete"}, "critical", "data store"},
		{Change{Type: "aws_sqs_queue", Action: "delete"}, "high", "creates it again"},
		{Change{Type: "aws_security_group", Action: "update", ChangedKeys: []string{"ingress"}}, "high", "reverts them"},
		{Change{Type: "aws_s3_bucket", Action: "update", ChangedKeys: []string{"tags.owner", "tags_all.owner"}}, "low", "only tags"},
		{Change{Type: "aws_sqs_queue", Action: "update", ChangedKeys: []string{"visibility_timeout_seconds"}}, "medium", "adopts the change"},
	} {
		d := c.change
		d.Risk = "medium"
		assessDrift(&d)
		if d.Risk != c.risk || !strings.Contains(strings.Join(d.Notes, " "), c.note) {
			t.Errorf("%s %s %v: risk %s notes %v", d.Type, d.Action, d.ChangedKeys, d.Risk, d.Notes)
		}
	}
}
