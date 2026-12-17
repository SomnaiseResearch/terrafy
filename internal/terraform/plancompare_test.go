package terraform

import (
	"encoding/json"
	"strings"
	"testing"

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
		"- aws_db_instance.main: replace in the previous plan, update in this one; replaced in the previous plan because of engine_version\n",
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
