package iamsim

import (
	"fmt"
	"sort"
	"strings"
)

// serviceTypes are the resource types an action's service acts on, for
// simulations that name no resource.
var serviceTypes = map[string][]string{
	"s3":             {"aws_s3_bucket"},
	"sqs":            {"aws_sqs_queue"},
	"sns":            {"aws_sns_topic"},
	"dynamodb":       {"aws_dynamodb_table"},
	"lambda":         {"aws_lambda_function"},
	"logs":           {"aws_cloudwatch_log_group"},
	"kinesis":        {"aws_kinesis_stream"},
	"ecr":            {"aws_ecr_repository"},
	"states":         {"aws_sfn_state_machine"},
	"events":         {"aws_cloudwatch_event_bus"},
	"secretsmanager": {"aws_secretsmanager_secret"},
	"ssm":            {"aws_ssm_parameter"},
	"kms":            {"aws_kms_key"},
}

// objectLevel says whether an S3 action acts on objects in a bucket
// rather than on the bucket.
func objectLevel(action string) bool {
	a := strings.ToLower(action)
	if !strings.HasPrefix(a, "s3:") {
		return false
	}
	return strings.Contains(a, "object") || a == "s3:abortmultipartupload" || a == "s3:listmultipartuploadparts"
}

// Resolve turns a reference into a target: an address in the
// configuration, optionally with a suffix for a part of it
// (aws_s3_bucket.data/uploads/*), an ARN, or "*" for every resource.
func (m *Model) Resolve(ref, action string) (Target, error) {
	if ref == "" || ref == "*" {
		return Target{ARN: "*"}, nil
	}
	if o, ok := m.Objects[ref]; ok {
		t := o.Target()
		if o.Type == "aws_s3_bucket" && objectLevel(action) {
			t.ARN += "/" + hole("object key")
		}
		return t, nil
	}
	// An address with a suffix: the longest object address it starts with.
	best := ""
	for addr := range m.Objects {
		if strings.HasPrefix(ref, addr) && len(addr) > len(best) && len(ref) > len(addr) && strings.ContainsRune("/:", rune(ref[len(addr)])) {
			best = addr
		}
	}
	if best != "" {
		t := m.Objects[best].Target()
		t.Address = ref
		t.ARN += ref[len(best):]
		return t, nil
	}
	if strings.HasPrefix(ref, "arn:") {
		for _, o := range m.Objects {
			if ref == o.ARN || strings.HasPrefix(ref, o.ARN+"/") {
				t := o.Target()
				t.Address, t.ARN = "", ref
				return t, nil
			}
		}
		return Target{ARN: ref}, nil
	}
	return Target{}, fmt.Errorf("%s is neither a resource of this module nor an ARN", ref)
}

// Defaults are the targets of an action when none is named: the module's
// objects of the action's service, else every resource.
func (m *Model) Defaults(action string) []string {
	prefix, _, _ := strings.Cut(strings.ToLower(action), ":")
	var out []string
	for _, typ := range serviceTypes[prefix] {
		for addr, o := range m.Objects {
			if o.Type == typ {
				out = append(out, addr)
			}
		}
	}
	sort.Strings(out)
	if len(out) == 0 {
		return []string{"*"}
	}
	return out
}

// Simulate decides whether a principal of the model may do an action on
// a reference.
func (m *Model) Simulate(principal, action, ref string) (Decision, error) {
	p, ok := m.Principals[principal]
	if !ok {
		return Decision{}, fmt.Errorf("%s is not a role or user of this module", principal)
	}
	t, err := m.Resolve(ref, action)
	if err != nil {
		return Decision{}, err
	}
	d := Evaluate(p, action, t)
	if ref == "" || ref == "*" {
		d.Resource = "*"
	}
	return d, nil
}

// Name renders a value with the module's ARNs replaced by the addresses
// of their objects, longest first.
func (m *Model) Name(s string) string {
	type pair struct{ arn, addr string }
	var pairs []pair
	for addr, o := range m.Objects {
		if len(o.ARN) > 12 && !HasHole(o.ARN[:min(len(o.ARN), 12)]) {
			pairs = append(pairs, pair{o.ARN, addr})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if len(pairs[i].arn) != len(pairs[j].arn) {
			return len(pairs[i].arn) > len(pairs[j].arn)
		}
		return pairs[i].addr < pairs[j].addr
	})
	for _, p := range pairs {
		if strings.HasPrefix(s, p.arn) {
			rest := s[len(p.arn):]
			if rest == "" || strings.ContainsRune("/:", rune(rest[0])) {
				return p.addr + rest
			}
		}
	}
	return s
}
