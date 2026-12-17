package iamsim

import (
	"sort"
	"strings"

	"github.com/zclconf/go-cty/cty"
)

// model links what the evaluation found: principals with their policies,
// objects with their resource policies.
func (l *loader) model() *Model {
	m := &Model{Dir: l.dir, Region: l.region, Account: l.account, Principals: map[string]*Principal{}, Objects: map[string]*Object{}, Notes: l.notes, l: l}
	byType := map[string][]*instance{}
	for _, in := range l.insts {
		if in.b.mode == "resource" {
			byType[in.b.typ] = append(byType[in.b.typ], in)
		}
	}
	// lookup finds the instances of a type one of whose identifying values
	// (name, id, arn, url) is value.
	lookup := func(typ, value string) []*instance {
		var out []*instance
		for _, in := range byType[typ] {
			for _, attr := range []string{"name", "id", "arn", "url", nameAttrs[typ]} {
				if attr != "" && l.symbolic(in, attr) == value {
					out = append(out, in)
					break
				}
			}
		}
		return out
	}
	for _, in := range l.insts {
		if in.b.mode != "resource" {
			continue
		}
		m.Objects[in.addr] = &Object{Address: in.addr, Type: in.b.typ, ARN: l.arn(in), File: in.b.file, Line: in.b.line, Values: in.static}
	}
	// policyByARN returns the statements of a managed policy.
	policyByARN := func(arn, source string) ([]Statement, string) {
		for _, in := range lookup("aws_iam_policy", arn) {
			sts, note := l.statementsOf(in, "policy", in.addr)
			return sts, note
		}
		if sts, ok := managedPolicy(arn); ok {
			return sts, ""
		}
		return nil, source + ": managed policy " + arn + " is not known offline"
	}
	groups := map[string]*Principal{} // group address -> its statements
	for _, typ := range []string{"aws_iam_role", "aws_iam_user", "aws_iam_group"} {
		for _, in := range byType[typ] {
			kind := strings.TrimPrefix(typ, "aws_iam_")
			p := &Principal{Address: in.addr, Kind: kind, ARN: l.arn(in), Name: l.name(in), File: in.b.file, Account: l.account}
			if typ == "aws_iam_role" {
				if sts, note := l.statementsOf(in, "assume_role_policy", in.addr+" trust policy"); note != "" {
					p.TrustUnknown = true
					m.Notes = append(m.Notes, note)
				} else {
					p.Trust = sts
				}
				blocks, _ := blocksOf(in.b.body, "inline_policy", l.instanceCtx(in, l.finalCtx()))
				for _, ib := range blocks {
					name, _ := attrString(ib, "name")
					text, ok := attrString(ib, "policy")
					source := in.addr + " inline policy " + name
					if !ok {
						p.Unknown = append(p.Unknown, source+": the policy is not known statically")
						continue
					}
					sts, err := ParseJSON(text, source)
					if err != nil {
						p.Unknown = append(p.Unknown, err.Error())
						continue
					}
					p.Identity = append(p.Identity, sts...)
				}
				if v, ok := in.static["managed_policy_arns"]; ok {
					arns, _ := stringList(v)
					for _, arn := range arns {
						sts, note := policyByARN(arn, in.addr)
						p.Identity = append(p.Identity, sts...)
						if note != "" {
							p.Unknown = append(p.Unknown, note)
						}
					}
				}
			}
			if _, ok := in.b.body.Attributes["permissions_boundary"]; ok {
				p.HasBoundary = true
				if arn, ok := in.stringOf("permissions_boundary"); ok {
					sts, note := policyByARN(arn, in.addr+" permissions boundary")
					p.Boundary = sts
					p.BoundaryUnknown = note != ""
				} else {
					p.BoundaryUnknown = true
				}
			}
			if typ == "aws_iam_group" {
				groups[in.addr] = p
				continue
			}
			m.Principals[in.addr] = p
		}
	}
	// principalsNamed finds the principals of a kind by name.
	principalsNamed := func(kind, name string) []*Principal {
		var out []*Principal
		for _, in := range lookup("aws_iam_"+kind, name) {
			if kind == "group" {
				out = append(out, groups[in.addr])
			} else {
				out = append(out, m.Principals[in.addr])
			}
		}
		return out
	}
	give := func(ps []*Principal, sts []Statement, note string) {
		for _, p := range ps {
			p.Identity = append(p.Identity, sts...)
			if note != "" {
				p.Unknown = append(p.Unknown, note)
			}
		}
	}
	for _, kind := range []string{"role", "user", "group"} {
		for _, in := range byType["aws_iam_"+kind+"_policy"] {
			name, _ := in.stringOf(kind)
			sts, note := l.statementsOf(in, "policy", in.addr)
			give(principalsNamed(kind, name), sts, note)
		}
		for _, in := range byType["aws_iam_"+kind+"_policy_attachment"] {
			name, _ := in.stringOf(kind)
			arn, ok := in.stringOf("policy_arn")
			if !ok {
				give(principalsNamed(kind, name), nil, in.addr+": the policy ARN is not known statically")
				continue
			}
			sts, note := policyByARN(arn, in.addr)
			give(principalsNamed(kind, name), sts, note)
		}
	}
	for _, in := range byType["aws_iam_role_policy_attachments_exclusive"] {
		name, _ := in.stringOf("role_name")
		v := in.static["policy_arns"]
		arns, ok := stringList(v)
		if v == cty.NilVal || !ok {
			give(principalsNamed("role", name), nil, in.addr+": the policy ARNs are not known statically")
			continue
		}
		for _, arn := range arns {
			sts, note := policyByARN(arn, in.addr)
			give(principalsNamed("role", name), sts, note)
		}
	}
	for _, in := range byType["aws_iam_policy_attachment"] {
		arn, ok := in.stringOf("policy_arn")
		for _, kind := range []string{"role", "user", "group"} {
			v, present := in.static[kind+"s"]
			names, _ := stringList(v)
			if !present {
				continue
			}
			for _, name := range names {
				if !ok {
					give(principalsNamed(kind, name), nil, in.addr+": the policy ARN is not known statically")
					continue
				}
				sts, note := policyByARN(arn, in.addr)
				give(principalsNamed(kind, name), sts, note)
			}
		}
	}
	// Users get the statements of their groups.
	member := func(user, group string) {
		for _, g := range principalsNamed("group", group) {
			for _, u := range principalsNamed("user", user) {
				u.Identity = append(u.Identity, g.Identity...)
				u.Unknown = append(u.Unknown, g.Unknown...)
			}
		}
	}
	for _, in := range byType["aws_iam_user_group_membership"] {
		user, _ := in.stringOf("user")
		gs, _ := stringList(in.static["groups"])
		for _, g := range gs {
			member(user, g)
		}
	}
	for _, in := range byType["aws_iam_group_membership"] {
		group, _ := in.stringOf("group")
		us, _ := stringList(in.static["users"])
		for _, u := range us {
			member(u, group)
		}
	}
	// Resource policies, standalone and inline.
	attach := func(objs []*instance, in *instance, attr string) {
		sts, note := l.statementsOf(in, attr, in.addr)
		for _, o := range objs {
			obj := m.Objects[o.addr]
			obj.Policies = append(obj.Policies, sts...)
			if note != "" {
				obj.PolicyUnknown = true
				m.Notes = append(m.Notes, note)
			}
			if obj.Type == "aws_kms_key" {
				obj.KeyPolicy = true
			}
		}
	}
	for typ, link := range map[string][2]string{
		"aws_s3_bucket_policy":             {"aws_s3_bucket", "bucket"},
		"aws_sqs_queue_policy":             {"aws_sqs_queue", "queue_url"},
		"aws_sns_topic_policy":             {"aws_sns_topic", "arn"},
		"aws_secretsmanager_secret_policy": {"aws_secretsmanager_secret", "secret_arn"},
		"aws_ecr_repository_policy":        {"aws_ecr_repository", "repository"},
	} {
		for _, in := range byType[typ] {
			value, ok := in.stringOf(link[1])
			if !ok {
				m.Notes = append(m.Notes, in.addr+": the "+link[0]+" it protects is not known statically")
				continue
			}
			attach(lookup(link[0], value), in, "policy")
		}
	}
	for _, typ := range []string{"aws_sqs_queue", "aws_sns_topic", "aws_kms_key", "aws_secretsmanager_secret", "aws_s3_bucket"} {
		for _, in := range byType[typ] {
			if _, ok := in.b.body.Attributes["policy"]; ok {
				attach([]*instance{in}, in, "policy")
			}
		}
	}
	for _, in := range byType["aws_lambda_permission"] {
		fn, _ := in.stringOf("function_name")
		var objs []*instance
		for _, f := range byType["aws_lambda_function"] {
			name, arn := l.name(f), l.arn(f)
			if fn == name || fn == arn || strings.HasPrefix(fn, arn+":") {
				objs = append(objs, f)
			}
		}
		action, _ := in.stringOf("action")
		principal, _ := in.stringOf("principal")
		st := Statement{Effect: "Allow", Actions: []string{action}, Source: in.addr}
		if strings.Contains(principal, ".amazonaws.com") {
			st.Principals = []string{"Service:" + principal}
		} else {
			st.Principals = []string{"AWS:" + principal}
		}
		st.CondValues = map[string][]string{}
		for attr, cond := range map[string]string{"source_arn": "ArnLike AWS:SourceArn", "source_account": "StringEquals AWS:SourceAccount", "principal_org_id": "StringEquals aws:PrincipalOrgID"} {
			if _, ok := in.b.body.Attributes[attr]; ok {
				st.Conditions = append(st.Conditions, cond)
				if v, ok := in.stringOf(attr); ok {
					op, key, _ := strings.Cut(cond, " ")
					st.CondValues[op+" "+strings.ToLower(key)] = []string{v}
				}
			}
		}
		sort.Strings(st.Conditions)
		for _, f := range objs {
			s := st
			s.Resources = []string{l.arn(f), l.arn(f) + ":*"}
			m.Objects[f.addr].Policies = append(m.Objects[f.addr].Policies, s)
		}
	}
	return m
}

// statementsOf parses a policy argument; the note says why it could not.
func (l *loader) statementsOf(in *instance, attr, source string) ([]Statement, string) {
	text, ok := in.stringOf(attr)
	if !ok {
		if _, present := in.b.body.Attributes[attr]; present {
			return nil, source + ": the policy is not known statically"
		}
		return nil, ""
	}
	sts, err := ParseJSON(text, source)
	if err != nil {
		return nil, err.Error()
	}
	return sts, ""
}
