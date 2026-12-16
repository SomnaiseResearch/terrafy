package upgrade

import (
	"strings"
	"testing"
)

const sampleChangelog = `## 6.29.0 (Unreleased)

BUG FIXES:

* resource/aws_s3_bucket: not yet released ([#1](https://example.com/1))

## 6.28.0 (January 7, 2026)

NOTES:

* resource/aws_dynamodb_global_secondary_index: This resource type is experimental. ([#44999](https://github.com/hashicorp/terraform-provider-aws/issues/44999))

BUG FIXES:

* resource/aws_s3_bucket: Fix perpetual diff in ` + "`object_lock_configuration`" + ` ([#45001](https://github.com/x/issues/45001))
* resource/aws_lambda_function: Fix timeout ([#45002](https://github.com/x/issues/45002))

## 6.0.0 (June 18, 2025)

BREAKING CHANGES:

* provider: The ` + "`region`" + ` argument is now per resource ([#40000](https://github.com/x/issues/40000))
* resource/aws_instance: Remove ` + "`cpu_core_count`" + ` ([#40001](https://github.com/x/issues/40001))

ENHANCEMENTS:

* resource/aws_s3_bucket: Add ` + "`region`" + ` argument ([#40002](https://github.com/x/issues/40002))

## 5.100.0 (June 1, 2025)

BUG FIXES:

* resource/aws_s3_bucket: Before the range ([#1](https://example.com/1))
`

func TestParseChangelog(t *testing.T) {
	c := ParseChangelog(sampleChangelog, "5.100.0", "6.28.0", map[string]bool{"aws_s3_bucket": true, "aws_instance": true})
	if c.Versions != 2 {
		t.Fatalf("versions %d", c.Versions)
	}
	if len(c.Breaking) != 2 || c.Breaking[0].Text != "provider: The `region` argument is now per resource" {
		t.Errorf("breaking: %+v", c.Breaking)
	}
	var behavior []string
	for _, e := range c.Behavior {
		behavior = append(behavior, e.Version+" "+e.Section+" "+e.Text)
	}
	got := strings.Join(behavior, "\n")
	want := "6.28.0 bug fixes resource/aws_s3_bucket: Fix perpetual diff in `object_lock_configuration`\n6.0.0 enhancements resource/aws_s3_bucket: Add `region` argument"
	if got != want {
		t.Errorf("behavior:\n%s\nwant:\n%s", got, want)
	}
	text := c.Text(10)
	if !strings.Contains(text, "Changelog, 2 release(s):") || strings.Contains(text, "aws_lambda_function") || strings.Contains(text, "not yet released") || strings.Contains(text, "Before the range") {
		t.Errorf("text:\n%s", text)
	}
}
