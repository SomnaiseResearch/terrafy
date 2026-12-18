package iamsim

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	testAccount = "111122223333"
	testRole    = "arn:aws:iam::111122223333:role/app"
	testBucket  = "arn:aws:s3:::data"
)

// statements parses the Statement array of a policy document; "" is no
// policy.
func statements(t *testing.T, source, list string) []Statement {
	t.Helper()
	if list == "" {
		return nil
	}
	sts, err := ParseJSON(`{"Version":"2012-10-17","Statement":`+list+`}`, source)
	if err != nil {
		t.Fatal(err)
	}
	return sts
}

// TestEvaluateDecisions runs Evaluate on one role in account 111122223333
// against hand-written policies. Each case names the decision IAM makes and
// why; where the decision depends on what the simulation cannot know
// (request context, values only apply knows, policies not known offline),
// the verdict must say so instead of being allowed or denied.
func TestEvaluateDecisions(t *testing.T) {
	allowAll := `[{"Effect":"Allow","Action":"*","Resource":"*"}]`
	cases := []struct {
		name string
		// identity, boundary and resource are the Statement arrays of the
		// identity policies, the permissions boundary and the resource
		// policies on the target.
		identity, boundary, resource  string
		hasBoundary, boundaryUnknown  bool
		kms, keyPolicy, policyUnknown bool
		unknown                       []string
		action, arn                   string
		want                          string
		// note is a part of the decision's notes, when it must explain.
		note string
	}{
		// Explicit deny: a matching deny without conditions wins over every allow.
		{name: "an identity deny wins over an identity allow: explicit-deny",
			identity: `[{"Effect":"Allow","Action":"s3:*","Resource":"*"},{"Effect":"Deny","Action":"s3:DeleteObject","Resource":"arn:aws:s3:::data/*"}]`,
			action:   "s3:DeleteObject", arn: testBucket + "/a", want: "explicit-deny"},
		{name: "a resource policy deny for everyone wins: explicit-deny",
			identity: allowAll, resource: `[{"Effect":"Deny","Principal":"*","Action":"s3:GetObject","Resource":"arn:aws:s3:::data/*"}]`,
			action: "s3:GetObject", arn: testBucket + "/a", want: "explicit-deny"},
		{name: "a resource policy deny for the account root covers its roles: explicit-deny",
			identity: allowAll, resource: `[{"Effect":"Deny","Principal":{"AWS":"arn:aws:iam::111122223333:root"},"Action":"s3:*","Resource":"*"}]`,
			action: "s3:GetObject", arn: testBucket + "/a", want: "explicit-deny"},
		{name: "a deny in the permissions boundary wins: explicit-deny",
			identity: allowAll, hasBoundary: true, boundary: `[{"Effect":"Allow","Action":"*","Resource":"*"},{"Effect":"Deny","Action":"iam:*","Resource":"*"}]`,
			action: "iam:CreateRole", arn: "*", want: "explicit-deny"},
		{name: "a deny with NotAction denies every other action: explicit-deny",
			identity: `[{"Effect":"Allow","Action":"s3:*","Resource":"*"},{"Effect":"Deny","NotAction":"s3:Get*","Resource":"*"}]`,
			action:   "s3:PutObject", arn: testBucket + "/a", want: "explicit-deny"},
		{name: "a deny with NotAction leaves the listed actions alone: allowed",
			identity: `[{"Effect":"Allow","Action":"s3:*","Resource":"*"},{"Effect":"Deny","NotAction":"s3:Get*","Resource":"*"}]`,
			action:   "s3:GetObject", arn: testBucket + "/a", want: "allowed"},
		{name: "a deny with NotPrincipal applies to every principal it does not list: explicit-deny",
			identity: allowAll, resource: `[{"Effect":"Deny","NotPrincipal":{"AWS":"arn:aws:iam::111122223333:role/admin"},"Action":"s3:*","Resource":"*"}]`,
			action: "s3:GetObject", arn: testBucket + "/a", want: "explicit-deny"},
		{name: "a deny with NotPrincipal that lists the role: unknown, IAM also matches the role's session and account",
			identity: allowAll, resource: `[{"Effect":"Deny","NotPrincipal":{"AWS":["arn:aws:iam::111122223333:role/app","arn:aws:iam::111122223333:root"]},"Action":"s3:*","Resource":"*"}]`,
			action: "s3:GetObject", arn: testBucket + "/a", want: "unknown", note: "a deny may apply"},
		{name: "an allow with NotPrincipal grants every principal it does not list: allowed",
			resource: `[{"Effect":"Allow","NotPrincipal":{"AWS":"arn:aws:iam::111122223333:role/other"},"Action":"sqs:SendMessage","Resource":"*"}]`,
			action:   "sqs:SendMessage", arn: "arn:aws:sqs:eu-central-1:111122223333:orders", want: "allowed"},

		// Implicit deny: nothing allows the request.
		{name: "no policy at all: denied",
			action: "s3:GetObject", arn: testBucket + "/a", want: "denied"},
		{name: "an allow of another action: denied",
			identity: `[{"Effect":"Allow","Action":"s3:PutObject","Resource":"*"}]`,
			action:   "s3:GetObject", arn: testBucket + "/a", want: "denied"},
		{name: "an allow on another resource: denied",
			identity: `[{"Effect":"Allow","Action":"s3:GetObject","Resource":"arn:aws:s3:::other/*"}]`,
			action:   "s3:GetObject", arn: testBucket + "/a", want: "denied"},
		{name: "an allow with NotAction leaves out the listed actions: denied",
			identity: `[{"Effect":"Allow","NotAction":"iam:*","Resource":"*"}]`,
			action:   "iam:CreateRole", arn: "*", want: "denied"},
		{name: "an allow with NotAction allows every other action: allowed",
			identity: `[{"Effect":"Allow","NotAction":"iam:*","Resource":"*"}]`,
			action:   "s3:GetObject", arn: testBucket + "/a", want: "allowed"},
		{name: "a permissions boundary that does not allow it limits the identity policy: denied",
			identity: allowAll, hasBoundary: true, boundary: `[{"Effect":"Allow","Action":"s3:*","Resource":"*"}]`,
			action: "dynamodb:GetItem", arn: "*", want: "denied", note: "the permissions boundary does not"},
		{name: "a resource policy that allows the account root delegates to IAM policies, which allow nothing: denied",
			resource: `[{"Effect":"Allow","Principal":{"AWS":"arn:aws:iam::111122223333:root"},"Action":"s3:*","Resource":"*"}]`,
			action:   "s3:GetObject", arn: testBucket + "/a", want: "denied"},
		{name: "a resource policy that allows another role: denied",
			resource: `[{"Effect":"Allow","Principal":{"AWS":"arn:aws:iam::111122223333:role/other"},"Action":"s3:*","Resource":"*"}]`,
			action:   "s3:GetObject", arn: testBucket + "/a", want: "denied"},
		{name: "a key policy without the role or the account root: denied, the identity policy alone does not grant it",
			identity: allowAll, kms: true, keyPolicy: true, resource: `[{"Effect":"Allow","Principal":{"AWS":"arn:aws:iam::111122223333:role/admin"},"Action":"kms:*","Resource":"*"}]`,
			action: "kms:Decrypt", arn: "arn:aws:kms:eu-central-1:111122223333:key/k", want: "denied", note: "the key policy neither allows the principal"},
		{name: "a key without a written key policy gets the default, which lets IAM policies decide: allowed",
			identity: allowAll, kms: true,
			action: "kms:Decrypt", arn: "arn:aws:kms:eu-central-1:111122223333:key/k", want: "allowed"},

		// Wildcards in actions and resources.
		{name: "a prefix wildcard in the action: allowed",
			identity: `[{"Effect":"Allow","Action":"s3:Get*","Resource":"*"}]`,
			action:   "s3:GetObject", arn: testBucket + "/a", want: "allowed"},
		{name: "a prefix wildcard does not cover other actions: denied",
			identity: `[{"Effect":"Allow","Action":"s3:Get*","Resource":"*"}]`,
			action:   "s3:PutObject", arn: testBucket + "/a", want: "denied"},
		{name: "actions compare without case: allowed",
			identity: `[{"Effect":"Allow","Action":"S3:getobject","Resource":"*"}]`,
			action:   "s3:GetObject", arn: testBucket + "/a", want: "allowed"},
		{name: "a question mark stands for one character: allowed",
			identity: `[{"Effect":"Allow","Action":"s3:Get?bject","Resource":"*"}]`,
			action:   "s3:GetObject", arn: testBucket + "/a", want: "allowed"},
		{name: "an object wildcard covers nested keys: allowed",
			identity: `[{"Effect":"Allow","Action":"s3:GetObject","Resource":"arn:aws:s3:::data/*"}]`,
			action:   "s3:GetObject", arn: testBucket + "/a/b/c", want: "allowed"},
		{name: "an object wildcard does not cover the bucket: denied",
			identity: `[{"Effect":"Allow","Action":"s3:ListBucket","Resource":"arn:aws:s3:::data/*"}]`,
			action:   "s3:ListBucket", arn: testBucket, want: "denied"},
		{name: "wildcards in region and name: allowed",
			identity: `[{"Effect":"Allow","Action":"sqs:SendMessage","Resource":"arn:aws:sqs:*:111122223333:orders-?"}]`,
			action:   "sqs:SendMessage", arn: "arn:aws:sqs:eu-central-1:111122223333:orders-1", want: "allowed"},

		// Resource matching.
		{name: "ARNs compare with case: denied",
			identity: `[{"Effect":"Allow","Action":"s3:GetObject","Resource":"arn:aws:s3:::Data/*"}]`,
			action:   "s3:GetObject", arn: testBucket + "/a", want: "denied"},
		{name: "NotResource allows what it does not list: allowed",
			identity: `[{"Effect":"Allow","Action":"s3:GetObject","NotResource":"arn:aws:s3:::data/secret/*"}]`,
			action:   "s3:GetObject", arn: testBucket + "/public/a", want: "allowed"},
		{name: "NotResource leaves out what it lists: denied",
			identity: `[{"Effect":"Allow","Action":"s3:GetObject","NotResource":"arn:aws:s3:::data/secret/*"}]`,
			action:   "s3:GetObject", arn: testBucket + "/secret/a", want: "denied"},
		{name: "a resource policy that names the role grants it without an identity policy: allowed",
			resource: `[{"Effect":"Allow","Principal":{"AWS":"arn:aws:iam::111122223333:role/app"},"Action":"sqs:SendMessage","Resource":"*"}]`,
			action:   "sqs:SendMessage", arn: "arn:aws:sqs:eu-central-1:111122223333:orders", want: "allowed"},

		// Conditions: the simulation cannot check request context offline.
		{name: "an allow with a condition: conditional",
			identity: `[{"Effect":"Allow","Action":"s3:ListBucket","Resource":"arn:aws:s3:::data","Condition":{"StringLike":{"s3:prefix":"public/*"}}}]`,
			action:   "s3:ListBucket", arn: testBucket, want: "conditional"},
		{name: "an allow without a condition next to one with a condition: allowed",
			identity: `[{"Effect":"Allow","Action":"s3:ListBucket","Resource":"arn:aws:s3:::data","Condition":{"StringLike":{"s3:prefix":"public/*"}}},{"Effect":"Allow","Action":"s3:ListBucket","Resource":"*"}]`,
			action:   "s3:ListBucket", arn: testBucket, want: "allowed"},
		{name: "a deny with a condition next to an allow: conditional, the deny applies when its condition holds",
			identity: allowAll, resource: `[{"Effect":"Deny","Principal":"*","Action":"s3:*","Resource":"arn:aws:s3:::data/*","Condition":{"StringNotEquals":{"aws:SourceVpce":"vpce-1a2b3c4d"}}}]`,
			action: "s3:GetObject", arn: testBucket + "/a", want: "conditional", note: "denies it when StringNotEquals aws:SourceVpce"},
		{name: "an identity deny with a condition: conditional",
			identity: `[{"Effect":"Allow","Action":"ec2:*","Resource":"*"},{"Effect":"Deny","Action":"ec2:*","Resource":"*","Condition":{"StringNotEquals":{"aws:RequestedRegion":"eu-central-1"}}}]`,
			action:   "ec2:RunInstances", arn: "*", want: "conditional", note: "denies it when StringNotEquals aws:RequestedRegion"},
		{name: "a deny with a condition and no allow: denied",
			resource: `[{"Effect":"Deny","Principal":"*","Action":"s3:*","Resource":"*","Condition":{"Bool":{"aws:SecureTransport":"false"}}}]`,
			action:   "s3:GetObject", arn: testBucket + "/a", want: "denied"},

		// Missing context: values only apply knows, policies not known offline.
		{name: "an account only apply knows against a literal account: unknown",
			identity: `[{"Effect":"Allow","Action":"sqs:SendMessage","Resource":"arn:aws:sqs:eu-central-1:111122223333:orders"}]`,
			action:   "sqs:SendMessage", arn: "arn:aws:sqs:{{region}}:{{account}}:orders", want: "unknown"},
		{name: "a hole that cannot match: denied",
			identity: `[{"Effect":"Allow","Action":"sqs:SendMessage","Resource":"arn:aws:sqs:eu-central-1:111122223333:other"}]`,
			action:   "sqs:SendMessage", arn: "arn:aws:sqs:{{region}}:{{account}}:orders", want: "denied"},
		{name: "a policy variable in the resource is filled in per request: unknown, not denied",
			identity: `[{"Effect":"Allow","Action":"s3:GetObject","Resource":"arn:aws:s3:::data/home/${aws:username}/*"}]`,
			action:   "s3:GetObject", arn: testBucket + "/home/alice/a", want: "unknown"},
		{name: "a policy variable that cannot match: denied",
			identity: `[{"Effect":"Allow","Action":"s3:GetObject","Resource":"arn:aws:s3:::other/home/${aws:username}/*"}]`,
			action:   "s3:GetObject", arn: testBucket + "/home/alice/a", want: "denied"},
		{name: "a deny with a policy variable next to an allow: unknown",
			identity: allowAll, resource: `[{"Effect":"Deny","Principal":"*","Action":"s3:*","Resource":"arn:aws:s3:::data/home/${aws:username}/*"}]`,
			action: "s3:GetObject", arn: testBucket + "/home/alice/a", want: "unknown", note: "a deny may apply"},
		{name: "a deny whose resource has a hole next to an allow: unknown",
			identity: allowAll, resource: `[{"Effect":"Deny","Principal":"*","Action":"s3:*","Resource":"arn:aws:s3:::{{bucket name}}/*"}]`,
			action: "s3:GetObject", arn: testBucket + "/a", want: "unknown", note: "a deny may apply"},
		{name: "a policy not known offline may allow what the known ones do not: unknown",
			unknown: []string{"aws_iam_role_policy.app: the policy is not known statically"},
			action:  "s3:GetObject", arn: testBucket + "/a", want: "unknown", note: "not known offline"},
		{name: "a boundary not known offline: unknown",
			identity: allowAll, hasBoundary: true, boundaryUnknown: true,
			action: "s3:GetObject", arn: testBucket + "/a", want: "unknown", note: "the permissions boundary decides"},
		{name: "a resource policy not known offline may grant it: unknown",
			policyUnknown: true,
			action:        "s3:GetObject", arn: testBucket + "/a", want: "unknown", note: "is not known statically"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := &Principal{Address: "aws_iam_role.app", Kind: "role", ARN: testRole, Account: testAccount,
				Identity: statements(t, "identity", c.identity), Boundary: statements(t, "boundary", c.boundary),
				HasBoundary: c.hasBoundary, BoundaryUnknown: c.boundaryUnknown, Unknown: c.unknown}
			target := Target{ARN: c.arn, Policies: statements(t, "resource", c.resource), KMS: c.kms, KeyPolicy: c.keyPolicy, PolicyUnknown: c.policyUnknown}
			d := Evaluate(p, c.action, target)
			if d.Verdict != c.want {
				t.Errorf("%s on %s: %s by %v (notes %v), want %s", c.action, c.arn, d.Verdict, d.By, d.Notes, c.want)
			}
			if c.note != "" && !strings.Contains(strings.Join(d.Notes, "\n"), c.note) {
				t.Errorf("notes %q lack %q", d.Notes, c.note)
			}
		})
	}
}

// TestConditionsAreNamed: a conditional verdict lists the conditions the
// allowing statements need, once each.
func TestConditionsAreNamed(t *testing.T) {
	p := &Principal{Address: "aws_iam_role.app", ARN: testRole, Account: testAccount, Identity: statements(t, "identity",
		`[{"Effect":"Allow","Action":"s3:ListBucket","Resource":"*","Condition":{"StringLike":{"s3:prefix":"public/*"},"Bool":{"aws:SecureTransport":"true"}}},`+
			`{"Effect":"Allow","Action":"s3:ListBucket","Resource":"*","Condition":{"StringLike":{"s3:prefix":"shared/*"}}}]`)}
	d := Evaluate(p, "s3:ListBucket", Target{ARN: testBucket})
	if d.Verdict != "conditional" || strings.Join(d.Conditions, ",") != "Bool aws:SecureTransport,StringLike s3:prefix" {
		t.Errorf("%s with conditions %v", d.Verdict, d.Conditions)
	}
	if len(d.By) != 2 {
		t.Errorf("by %v, want both statements", d.By)
	}
}

// TestTrustAndServiceDecisions: trust policies and resource policies for
// AWS services follow the same rules: a deny without conditions wins, an
// allow with conditions is conditional, and so is an allow next to a deny
// with conditions. NotPrincipal applies to every principal it does not
// list.
func TestTrustAndServiceDecisions(t *testing.T) {
	trust := func(list string) *Principal {
		return &Principal{Address: "aws_iam_role.app", ARN: testRole, Account: testAccount, Trust: statements(t, "trust", list)}
	}
	allowLambda := `{"Effect":"Allow","Principal":{"Service":"lambda.amazonaws.com"},"Action":"sts:AssumeRole"}`
	for _, c := range []struct {
		name, trust, service, want string
	}{
		{"the service is trusted: allowed", "[" + allowLambda + "]", "lambda.amazonaws.com", "allowed"},
		{"another service is trusted: denied", "[" + allowLambda + "]", "ecs-tasks.amazonaws.com", "denied"},
		{"a deny for the service wins: denied", "[" + allowLambda + `,{"Effect":"Deny","Principal":{"Service":"lambda.amazonaws.com"},"Action":"sts:AssumeRole"}]`, "lambda.amazonaws.com", "denied"},
		{"a deny with a condition: conditional", "[" + allowLambda + `,{"Effect":"Deny","Principal":"*","Action":"sts:AssumeRole","Condition":{"StringNotEquals":{"aws:SourceAccount":"111122223333"}}}]`, "lambda.amazonaws.com", "conditional"},
		{"an allow with a condition: conditional", `[{"Effect":"Allow","Principal":{"Service":"lambda.amazonaws.com"},"Action":"sts:AssumeRole","Condition":{"StringEquals":{"aws:SourceAccount":"111122223333"}}}]`, "lambda.amazonaws.com", "conditional"},
		{"a deny with NotPrincipal that does not list the service: denied", "[" + allowLambda + `,{"Effect":"Deny","NotPrincipal":{"Service":"ecs-tasks.amazonaws.com"},"Action":"sts:AssumeRole"}]`, "lambda.amazonaws.com", "denied"},
		{"a deny with NotPrincipal that lists the service: allowed", "[" + allowLambda + `,{"Effect":"Deny","NotPrincipal":{"Service":"lambda.amazonaws.com"},"Action":"sts:AssumeRole"}]`, "lambda.amazonaws.com", "allowed"},
	} {
		if got := Trusts(trust(c.trust), c.service); got != c.want {
			t.Errorf("trust, %s: got %s", c.name, got)
		}
	}
	queue := "arn:aws:sqs:eu-central-1:111122223333:orders"
	allowS3 := `{"Effect":"Allow","Principal":{"Service":"s3.amazonaws.com"},"Action":"sqs:SendMessage","Resource":"` + queue + `"}`
	for _, c := range []struct {
		name, policy, want string
		unknown            bool
	}{
		{"the queue policy lets S3 in: allowed", "[" + allowS3 + "]", "allowed", false},
		{"no queue policy: denied", "", "denied", false},
		{"a queue policy not known offline: unknown", "", "unknown", true},
		{"a deny for everyone wins: explicit-deny", "[" + allowS3 + `,{"Effect":"Deny","Principal":"*","Action":"sqs:*","Resource":"*"}]`, "explicit-deny", false},
		{"a deny with a condition: conditional", "[" + allowS3 + `,{"Effect":"Deny","Principal":"*","Action":"sqs:*","Resource":"*","Condition":{"Bool":{"aws:SecureTransport":"false"}}}]`, "conditional", false},
		{"a deny with NotPrincipal that does not list the service: explicit-deny", "[" + allowS3 + `,{"Effect":"Deny","NotPrincipal":{"AWS":"arn:aws:iam::111122223333:role/admin"},"Action":"sqs:*","Resource":"*"}]`, "explicit-deny", false},
	} {
		target := Target{ARN: queue, Policies: statements(t, "queue policy", c.policy), PolicyUnknown: c.unknown}
		if got := ServiceMay("s3.amazonaws.com", "sqs:SendMessage", target); got != c.want {
			t.Errorf("service, %s: got %s", c.name, got)
		}
	}
}

// TestParseJSON reads the forms a policy document takes: one statement
// or a list, strings or lists, principals as "*" or by type, Sids.
func TestParseJSON(t *testing.T) {
	sts, err := ParseJSON(`{"Statement":{"Sid":"One","Effect":"Allow","Action":"s3:GetObject","Resource":["a","b"],"Principal":{"AWS":"*","Service":["b.amazonaws.com","a.amazonaws.com"]},"NotPrincipal":{"AWS":"arn:aws:iam::1:root"}}}`, "doc")
	if err != nil || len(sts) != 1 {
		t.Fatalf("%v %+v", err, sts)
	}
	s := sts[0]
	if s.Source != `doc, statement "One"` || strings.Join(s.Resources, ",") != "a,b" || strings.Join(s.Principals, ",") != "*,Service:a.amazonaws.com,Service:b.amazonaws.com" {
		t.Errorf("%+v", s)
	}
	if strings.Join(s.NotPrincipals, ",") != "AWS:arn:aws:iam::1:root" {
		t.Errorf("not principals %v", s.NotPrincipals)
	}
	if _, err := ParseJSON(`{"Statement":`, "broken"); err == nil || !strings.HasPrefix(err.Error(), "broken: not a policy document") {
		t.Errorf("broken document: %v", err)
	}
}

// TestBoundaryBlocks: a known boundary that leaves out every action of a
// pattern blocks it; an unknown one never does.
func TestBoundaryBlocks(t *testing.T) {
	p := &Principal{HasBoundary: true, Boundary: statements(t, "boundary", `[{"Effect":"Allow","Action":["s3:*","logs:*"],"Resource":"*"}]`)}
	if BoundaryBlocks(p, "s3:*") || !BoundaryBlocks(p, "dynamodb:*") {
		t.Error("known boundary")
	}
	p.BoundaryUnknown = true
	if BoundaryBlocks(p, "dynamodb:*") {
		t.Error("an unknown boundary blocks")
	}
	if BoundaryBlocks(&Principal{}, "dynamodb:*") {
		t.Error("no boundary blocks")
	}
}

// TestNotPrincipalFromConfig: not_principals of an aws_iam_policy_document
// reach the simulation, so a bucket policy that denies everyone but an
// admin role denies the worker.
func TestNotPrincipalFromConfig(t *testing.T) {
	dir := t.TempDir()
	src := `resource "aws_s3_bucket" "data" {
  bucket = "data"
}

resource "aws_iam_role" "worker" {
  name               = "worker"
  assume_role_policy = jsonencode({ Version = "2012-10-17", Statement = [{ Effect = "Allow", Principal = { Service = "lambda.amazonaws.com" }, Action = "sts:AssumeRole" }] })
}

resource "aws_iam_role_policy" "worker" {
  role   = aws_iam_role.worker.name
  policy = jsonencode({ Version = "2012-10-17", Statement = [{ Effect = "Allow", Action = "s3:GetObject", Resource = "${aws_s3_bucket.data.arn}/*" }] })
}

data "aws_iam_policy_document" "data" {
  statement {
    effect    = "Deny"
    actions   = ["s3:*"]
    resources = [aws_s3_bucket.data.arn, "${aws_s3_bucket.data.arn}/*"]
    not_principals {
      type        = "AWS"
      identifiers = ["arn:aws:iam::111122223333:role/admin"]
    }
  }
}

resource "aws_s3_bucket_policy" "data" {
  bucket = aws_s3_bucket.data.id
  policy = data.aws_iam_policy_document.data.json
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := Load(dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	d, err := m.Simulate("aws_iam_role.worker", "s3:GetObject", "aws_s3_bucket.data")
	if err != nil {
		t.Fatal(err)
	}
	if d.Verdict != "explicit-deny" || strings.Join(d.By, "") != "aws_s3_bucket_policy.data, statement 1" {
		t.Errorf("%s by %v (notes %v)", d.Verdict, d.By, d.Notes)
	}
}

// TestPolicyVariablesFromConfig: aws_iam_policy_document writes IAM policy
// variables as &{...}, which AWS fills in per request as ${...}; the
// simulation cannot know them and must not call the request denied.
func TestPolicyVariablesFromConfig(t *testing.T) {
	dir := t.TempDir()
	src := `resource "aws_s3_bucket" "home" {
  bucket = "home"
}

resource "aws_iam_user" "dev" {
  name = "dev"
}

data "aws_iam_policy_document" "home" {
  statement {
    actions   = ["s3:GetObject"]
    resources = ["${aws_s3_bucket.home.arn}/&{aws:username}/*"]
  }
}

resource "aws_iam_user_policy" "home" {
  user   = aws_iam_user.dev.name
  policy = data.aws_iam_policy_document.home.json
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := Load(dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	for ref, want := range map[string]string{"aws_s3_bucket.home/dev/notes.txt": "unknown", "arn:aws:s3:::other/dev/notes.txt": "denied"} {
		d, err := m.Simulate("aws_iam_user.dev", "s3:GetObject", ref)
		if err != nil {
			t.Fatal(err)
		}
		if d.Verdict != want {
			t.Errorf("%s: %s by %v (notes %v), want %s", ref, d.Verdict, d.By, d.Notes, want)
		}
	}
}
