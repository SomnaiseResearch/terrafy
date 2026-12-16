package scan

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/policy"
)

// compensation is a way to meet a check that some scanners do not know: a
// finding about topic on a resource of type is met when a resource of
// type by references it through refAttr.
type compensation struct {
	typ     string
	topic   *regexp.Regexp
	by      string
	refAttr string
	how     string
}

// compensations are the known ways the scanners' checks lag behind the
// providers: CloudFront's standard logging v2 goes through CloudWatch Logs
// delivery resources, not the distribution's logging_config.
var compensations = []compensation{
	{typ: "aws_cloudfront_distribution", topic: regexp.MustCompile(`(?i)logg`), by: "aws_cloudwatch_log_delivery_source", refAttr: "resource_arn",
		how: "standard logging v2 through %s"},
}

// Compensate drops findings the configuration meets in a way the scanner
// does not know, and says which and how.
func Compensate(findings []Finding, in *policy.Input) ([]Finding, []string) {
	var out []Finding
	var notes []string
	for _, f := range findings {
		if by := compensatedBy(f, in); by != "" {
			notes = append(notes, fmt.Sprintf("%s: %q is met by %s, which %s does not know", f.Resource, f.Title, by, f.Tool))
			continue
		}
		out = append(out, f)
	}
	return out, notes
}

func compensatedBy(f Finding, in *policy.Input) string {
	if f.Resource == "" {
		return ""
	}
	typ := f.Resource
	if i := strings.IndexByte(typ, '.'); i > 0 {
		typ = typ[:i]
	}
	text := f.Title + " " + f.Description + " " + f.Topic
	for _, c := range compensations {
		if c.typ != typ || !c.topic.MatchString(text) {
			continue
		}
		for _, r := range in.Resources {
			if r.Type != c.by || r.Mode != "managed" {
				continue
			}
			for _, ref := range r.Refs[c.refAttr] {
				if ref == f.Resource || strings.HasPrefix(f.Resource, ref+"[") {
					return fmt.Sprintf(c.how, r.Address)
				}
			}
		}
	}
	return ""
}
