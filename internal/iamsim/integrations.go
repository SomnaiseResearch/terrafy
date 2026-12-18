package iamsim

import (
	"fmt"
	"sort"
	"strings"
)

// ServiceMay says whether the resource policies of a target let an AWS
// service principal, such as s3.amazonaws.com, do an action on it:
// allowed, conditional, unknown, explicit-deny or denied. A service has
// no identity policies; a KMS key's policy must name the service itself.
func ServiceMay(service, action string, t Target) string {
	v, _ := serviceGrant(service, action, t, "")
	return v
}

// serviceGrant is ServiceMay for a request from a source (a bucket, a
// rule, a topic; "" when not known), with the statements that grant it.
func serviceGrant(service, action string, t Target, source string) (string, []string) {
	t.Policies = forSource(t.Policies, source)
	named := func(s Statement, _ bool) outcome {
		best := oNo
		for _, pr := range s.Principals {
			switch {
			case pr == "*" || pr == "Service:"+service:
				return oYes
			case strings.HasPrefix(pr, "Service:") && HasHole(pr):
				best = oMaybe
			}
		}
		return best
	}
	condDeny := false
	for _, s := range t.Policies {
		if strings.EqualFold(s.Effect, "Deny") && actionMatches(s, action) &&
			resourceMatches(s, t.ARN) == oYes && named(s, true) == oYes {
			if len(s.Conditions) > 0 {
				// It applies to the requests that meet its conditions.
				condDeny = true
				continue
			}
			return "explicit-deny", []string{s.Source}
		}
	}
	sc := allows(t.Policies, action, t.ARN, named)
	o := sc.o
	if condDeny && o == oYes {
		o = oCond
	}
	if t.PolicyUnknown && o < oMaybe {
		o = oMaybe
	}
	return map[outcome]string{oYes: "allowed", oCond: "conditional", oMaybe: "unknown", oNo: "denied"}[o], sc.by
}

// integrations checks the deliveries between services the configuration
// sets up: each needs the receiving resource's policy to let the sending
// service in, or nothing arrives. The principals and actions follow the
// AWS documentation of S3 event notifications, SNS subscriptions,
// EventBridge targets, API Gateway, CloudWatch Logs subscription filters
// and Lambda targets of load balancers.
func (m *Model) integrations() []Requirement {
	var out []Requirement
	addrs := make([]string, 0, len(m.Objects))
	for a := range m.Objects {
		addrs = append(addrs, a)
	}
	sort.Strings(addrs)
	for _, addr := range addrs {
		o := m.Objects[addr]
		switch o.Type {
		case "aws_s3_bucket_notification":
			name, _ := stringValue(o, "bucket")
			bucket := m.objectNamed("aws_s3_bucket", name)
			source, sourceARN := "the bucket's ARN", ""
			if bucket != nil {
				source, sourceARN = bucket.Address+".arn", bucket.ARN
			}
			for kind, attr := range map[string]string{"lambda_function": "lambda_function_arn", "queue": "queue_arn", "topic": "topic_arn"} {
				for _, arn := range m.l.nestedAll(o.Address, kind, attr) {
					if t := m.receiver(arn); t != nil {
						// S3 checks the destination when the notification is
						// configured (PutBucketNotificationConfiguration) and
						// refuses the whole configuration when it fails.
						out = append(out, m.deliver(o, "s3.amazonaws.com", source, sourceARN, t, "the apply fails: S3 checks the destination when the notification is configured and refuses the whole configuration")...)
					}
				}
			}
		case "aws_sns_topic_subscription":
			protocol, _ := stringValue(o, "protocol")
			endpoint, _ := stringValue(o, "endpoint")
			topic, _ := stringValue(o, "topic_arn")
			source, sourceARN := "the topic's ARN", topic
			if t, _ := m.objectByARN(topic); t != nil {
				source = t.Address + ".arn"
			}
			if t := m.receiver(endpoint); t != nil && (protocol == "sqs" && t.Type == "aws_sqs_queue" || protocol == "lambda" && t.Type == "aws_lambda_function") {
				out = append(out, m.deliver(o, "sns.amazonaws.com", source, sourceARN, t, "messages published to the topic never reach it")...)
			}
		case "aws_cloudwatch_event_target":
			arn, _ := stringValue(o, "arn")
			t := m.receiver(arn)
			if t == nil {
				continue
			}
			rule, _ := stringValue(o, "rule")
			source, sourceARN := "the rule's ARN", ""
			if r := m.objectNamed("aws_cloudwatch_event_rule", rule); r != nil {
				source = r.Address + ".arn"
				// Rules on another bus have that bus in their ARN.
				if bus, _ := stringValue(r, "event_bus_name"); bus == "" || bus == "default" {
					sourceARN = r.ARN
				}
			}
			// With a role, EventBridge uses the role's permissions instead
			// of the target's resource policy.
			if role := m.roleOf(o, "role_arn"); role != nil {
				action := deliveryAction(t.Type)
				if action != "" {
					if v := Evaluate(role, action, t.Target()).Verdict; v == "denied" || v == "explicit-deny" {
						out = append(out, Requirement{Address: o.Address, Role: role.Address, Files: m.filesOf(o, t),
							Text: fmt.Sprintf("%s: its role %s may not %s on %s, so the rule's events never reach it; grant it in the role's policy.", o.Address, role.Address, action, t.Address)})
					}
				}
				continue
			}
			out = append(out, m.deliver(o, "events.amazonaws.com", source, sourceARN, t, "the rule's events never reach it")...)
		case "aws_apigatewayv2_integration", "aws_api_gateway_integration":
			attr := "integration_uri"
			if o.Type == "aws_api_gateway_integration" {
				attr = "uri"
			}
			if _, withRole := o.Values["credentials_arn"]; withRole {
				continue
			}
			if _, withRole := o.Values["credentials"]; withRole {
				continue
			}
			uri, _ := stringValue(o, attr)
			if f := m.functionFor(uri); f != nil {
				out = append(out, m.deliver(o, "apigateway.amazonaws.com", "the API's execution ARN", "", f, "requests through the API fail")...)
			}
		case "aws_cloudwatch_log_subscription_filter":
			dest, _ := stringValue(o, "destination_arn")
			if f := m.functionFor(dest); f != nil {
				group, _ := stringValue(o, "log_group_name")
				source := "the log group's ARN"
				if g := m.objectNamed("aws_cloudwatch_log_group", group); g != nil {
					source = g.Address + ".arn"
				}
				out = append(out, m.deliver(o, "logs.amazonaws.com", source, "", f, "the log events never reach it")...)
			}
		case "aws_lb_target_group_attachment":
			id, _ := stringValue(o, "target_id")
			if f := m.functionFor(id); f != nil {
				tg, _ := stringValue(o, "target_group_arn")
				source := "the target group's ARN"
				if t, _ := m.objectByARN(tg); t != nil {
					source = t.Address + ".arn"
				}
				out = append(out, m.deliver(o, "elasticloadbalancing.amazonaws.com", source, tg, f, "requests to the target group fail")...)
			}
		}
	}
	return out
}

// deliveryAction is what a service needs on a receiving resource.
func deliveryAction(typ string) string {
	switch typ {
	case "aws_lambda_function":
		return "lambda:InvokeFunction"
	case "aws_sqs_queue":
		return "sqs:SendMessage"
	case "aws_sns_topic":
		return "sns:Publish"
	}
	return ""
}

// deliver checks that a service may deliver to a receiving resource, and
// for S3 into an encrypted queue or topic, that it may use the key.
func (m *Model) deliver(workload *Object, service, source, sourceARN string, t *Object, consequence string) []Requirement {
	action := deliveryAction(t.Type)
	if action == "" {
		return nil
	}
	var out []Requirement
	v, by := serviceGrant(service, action, t.Target(), sourceARN)
	if service == "s3.amazonaws.com" && (v == "allowed" || v == "conditional") {
		out = append(out, m.ordered(workload, t, by)...)
	}
	if v == "denied" || v == "explicit-deny" {
		var fix string
		switch t.Type {
		case "aws_lambda_function":
			fix = fmt.Sprintf("add an aws_lambda_permission for %s with principal = %q and source_arn = %s", t.Address, service, source)
		case "aws_sqs_queue":
			fix = fmt.Sprintf("allow %s sqs:SendMessage in the queue policy of %s, on condition that aws:SourceArn is %s", service, t.Address, source)
		case "aws_sns_topic":
			fix = fmt.Sprintf("allow %s sns:Publish in the topic policy of %s, on condition that aws:SourceArn is %s", service, t.Address, source)
		}
		out = append(out, Requirement{Address: workload.Address, Files: m.filesOf(workload, t),
			Text: fmt.Sprintf("%s: %s may not %s on %s, so %s; %s.", workload.Address, service, action, t.Address, consequence, fix)})
	}
	if service == "s3.amazonaws.com" && (t.Type == "aws_sqs_queue" || t.Type == "aws_sns_topic") {
		if k := m.keyOf(t, "kms_master_key_id"); k != nil {
			var missing []string
			for _, a := range []string{"kms:GenerateDataKey", "kms:Decrypt"} {
				if v := ServiceMay(service, a, k.Target()); v == "denied" || v == "explicit-deny" {
					missing = append(missing, a)
				}
			}
			if len(missing) > 0 {
				out = append(out, Requirement{Address: workload.Address, Files: m.filesOf(workload, k),
					Text: fmt.Sprintf("%s: %s is encrypted with %s, whose key policy does not let %s %s, so the bucket's events never reach it; allow them in the key policy.",
						workload.Address, t.Address, k.Address, service, strings.Join(missing, " and "))})
			}
		}
	}
	return out
}

// receiver finds the function, queue or topic an ARN names.
func (m *Model) receiver(arn string) *Object {
	if f := m.functionFor(arn); f != nil {
		return f
	}
	if t, kind := m.objectByARN(arn); t != nil && (kind == "aws_sqs_queue" || kind == "aws_sns_topic") {
		return t
	}
	return nil
}

// objectNamed finds an object of a type by its name or id.
func (m *Model) objectNamed(typ, value string) *Object {
	if value == "" {
		return nil
	}
	for _, o := range m.Objects {
		if o.Type != typ {
			continue
		}
		for _, attr := range []string{"name", "id", "arn", nameAttrs[typ]} {
			if attr != "" && m.l.symbolicOf(o.Address, attr) == value {
				return o
			}
		}
	}
	return nil
}

// filesOf names the files of a workload, its receiving resource and the
// resource policies on it.
func (m *Model) filesOf(workload, t *Object) []string {
	set := map[string]bool{workload.File: true, t.File: true}
	for _, s := range t.Policies {
		addr, _, _ := strings.Cut(s.Source, ",")
		if o, ok := m.Objects[addr]; ok {
			set[o.File] = true
		}
	}
	var out []string
	for f := range set {
		if f != "" {
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out
}

// ordered checks that an S3 notification depends on the resources that
// grant S3 its destination: S3 checks the grant when the notification is
// configured, and Terraform creates resources without a dependency
// between them at the same time, so the apply fails now and then.
func (m *Model) ordered(workload, t *Object, by []string) []Requirement {
	var grants []string
	for _, src := range by {
		addr, _, _ := strings.Cut(src, ",")
		addr, _, _ = strings.Cut(addr, " ")
		base, _, _ := strings.Cut(addr, "[")
		tbase, _, _ := strings.Cut(t.Address, "[")
		if base == tbase {
			// A policy on the destination itself: the notification refers
			// to the destination, so it comes after it.
			return nil
		}
		if _, ok := m.Objects[addr]; !ok {
			continue
		}
		wbase, _, _ := strings.Cut(workload.Address, "[")
		if m.l.dependsOn(wbase, base) {
			return nil
		}
		grants = append(grants, base)
	}
	if len(grants) == 0 {
		return nil
	}
	return []Requirement{{Address: workload.Address, Files: m.filesOf(workload, t),
		Text: fmt.Sprintf("%s does not depend on %s, which lets S3 deliver to %s: S3 checks that when the notification is configured, and Terraform may create both at the same time, so the apply fails now and then; add depends_on = [%s].",
			workload.Address, strings.Join(grants, ", "), t.Address, strings.Join(grants, ", "))}}
}

// forSource narrows statements to a request from a source ARN: one whose
// aws:SourceArn condition names only other sources does not apply, and
// one whose aws:SourceArn condition the source meets no longer counts it
// as a condition.
func forSource(list []Statement, source string) []Statement {
	if source == "" {
		return list
	}
	var out []Statement
	for _, s := range list {
		key, values := "", []string(nil)
		for k, v := range s.CondValues {
			if strings.HasSuffix(k, " aws:sourcearn") {
				key, values = k, v
			}
		}
		if key == "" {
			out = append(out, s)
			continue
		}
		like := strings.HasPrefix(strings.ToLower(key), "arnlike") || strings.HasPrefix(strings.ToLower(key), "stringlike")
		best := oNo
		for _, v := range values {
			if like {
				best = or(best, matchARN(v, source))
			} else {
				best = or(best, sameValue(v, source))
			}
		}
		switch best {
		case oNo:
			continue
		case oYes:
			var conds []string
			for _, c := range s.Conditions {
				if !strings.HasSuffix(strings.ToLower(c), " aws:sourcearn") {
					conds = append(conds, c)
				}
			}
			s.Conditions = conds
		}
		out = append(out, s)
	}
	return out
}
