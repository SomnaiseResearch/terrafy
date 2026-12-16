package sandbox

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Authorizer names the IAM actions that authorize an API operation of the
// service with an IAM prefix; ok is false when it knows none.
type Authorizer func(ctx context.Context, prefix, operation string) (actions []string, ok bool, err error)

// Roles are the IAM actions a pipeline needs for one module, from the
// requests of a sandbox apply, a second plan and a destroy: plan reads
// (every plan, apply and destroy needs them), apply adds what creating and
// changing takes, destroy what deleting takes.
type Roles struct {
	Plan    []string `json:"plan"`
	Apply   []string `json:"apply"`
	Destroy []string `json:"destroy"`
	// Unmapped are requests (Service/Operation) the service reference
	// names no action for.
	Unmapped []string `json:"unmapped,omitempty"`
	// Calls counts the distinct requests.
	Calls int `json:"calls"`
}

// sdkPrefixes maps the AWS SDK's service IDs, as the provider logs them,
// to IAM service prefixes where they differ from the ID in lowercase
// without spaces.
var sdkPrefixes = map[string]string{
	"CloudWatch Logs":             "logs",
	"Elastic Load Balancing v2":   "elasticloadbalancing",
	"Elastic Load Balancing":      "elasticloadbalancing",
	"Auto Scaling":                "autoscaling",
	"Application Auto Scaling":    "application-autoscaling",
	"Route 53":                    "route53",
	"Route 53 Domains":            "route53domains",
	"API Gateway":                 "apigateway",
	"ApiGatewayV2":                "apigateway",
	"SFN":                         "states",
	"EventBridge":                 "events",
	"CloudWatch Events":           "events",
	"EFS":                         "elasticfilesystem",
	"OpenSearch":                  "es",
	"Elasticsearch Service":       "es",
	"Cognito Identity Provider":   "cognito-idp",
	"Cognito Identity":            "cognito-identity",
	"SESv2":                       "ses",
	"Resource Groups Tagging API": "tag",
	"S3 Control":                  "s3",
	"Config Service":              "config",
	"ECR PUBLIC":                  "ecr-public",
	"Service Discovery":           "servicediscovery",
	"Kafka":                       "kafka",
	"Pipes":                       "pipes",
	"Scheduler":                   "scheduler",
	"Lambda":                      "lambda",
}

// iamPrefix returns the IAM service prefix of an SDK service ID.
func iamPrefix(service string) string {
	if p, ok := sdkPrefixes[service]; ok {
		return p
	}
	return strings.ToLower(strings.ReplaceAll(service, " ", ""))
}

// setupCall reports requests the provider makes to find the account,
// which need no permission of their own: sts:GetCallerIdentity is always
// allowed, and iam:GetUser is a fallback when it fails.
func setupCall(c APICall) bool {
	return c.ResourceType == "" && ((c.Service == "STS" && c.Operation == "GetCallerIdentity") || (c.Service == "IAM" && c.Operation == "GetUser"))
}

// sameService keeps the actions of the request's own service when there
// are any: the reference also lists actions of related services that can
// authorize an operation (s3express for directory buckets), which the
// recorded request did not need.
func sameService(actions []string, prefix string) []string {
	var own []string
	for _, a := range actions {
		if strings.HasPrefix(a, prefix+":") {
			own = append(own, a)
		}
	}
	if len(own) == 0 {
		return actions
	}
	return own
}

// RolesFrom turns recorded requests into the actions of each role, with
// the actions the service reference says authorize each operation.
func RolesFrom(ctx context.Context, calls []APICall, auth Authorizer) (*Roles, error) {
	sets := map[string]map[string]bool{"plan": {}, "apply": {}, "destroy": {}}
	unmapped := map[string]bool{}
	seen := map[string]bool{}
	for _, c := range calls {
		if setupCall(c) {
			continue
		}
		seen[c.Service+"/"+c.Operation] = true
		actions, ok, err := auth(ctx, iamPrefix(c.Service), c.Operation)
		if err != nil {
			return nil, fmt.Errorf("the AWS service reference names the actions of each operation and could not be read: %w", err)
		}
		if !ok {
			unmapped[c.Service+"/"+c.Operation] = true
			continue
		}
		for _, a := range sameService(actions, iamPrefix(c.Service)) {
			sets[c.Phase][a] = true
		}
	}
	list := func(sets ...map[string]bool) []string {
		all := map[string]bool{}
		for _, s := range sets {
			for a := range s {
				all[a] = true
			}
		}
		out := make([]string, 0, len(all))
		for a := range all {
			out = append(out, a)
		}
		sort.Strings(out)
		return out
	}
	r := &Roles{
		Plan:    list(sets["plan"]),
		Apply:   list(sets["plan"], sets["apply"]),
		Destroy: list(sets["plan"], sets["destroy"]),
		Calls:   len(seen),
	}
	for u := range unmapped {
		r.Unmapped = append(r.Unmapped, u)
	}
	sort.Strings(r.Unmapped)
	return r, nil
}

// PolicyJSON renders actions as an IAM policy document with one statement
// per service. Resources are "*": the recording names operations, not the
// objects they touched, so scope them to the ARNs the module creates.
func PolicyJSON(sid string, actions []string) string {
	byService := map[string][]string{}
	var services []string
	for _, a := range actions {
		svc, _, _ := strings.Cut(a, ":")
		if byService[svc] == nil {
			services = append(services, svc)
		}
		byService[svc] = append(byService[svc], a)
	}
	sort.Strings(services)
	type statement struct {
		Sid      string   `json:"Sid"`
		Effect   string   `json:"Effect"`
		Action   []string `json:"Action"`
		Resource string   `json:"Resource"`
	}
	doc := struct {
		Version   string      `json:"Version"`
		Statement []statement `json:"Statement"`
	}{Version: "2012-10-17"}
	for _, svc := range services {
		doc.Statement = append(doc.Statement, statement{
			Sid: sid + sidPart(svc), Effect: "Allow", Action: byService[svc], Resource: "*",
		})
	}
	data, _ := json.MarshalIndent(doc, "", "  ")
	return string(data)
}

// sidPart turns a service prefix into letters for a statement ID:
// cognito-idp becomes CognitoIdp.
func sidPart(svc string) string {
	var b strings.Builder
	upper := true
	for _, r := range svc {
		switch {
		case r == '-' || r == '_':
			upper = true
		case upper:
			b.WriteString(strings.ToUpper(string(r)))
			upper = false
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Summary renders the roles for a person or a model.
func (r *Roles) Summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "The provider made %d distinct AWS requests while applying, planning again and destroying in the sandbox.\n\n", r.Calls)
	fmt.Fprintf(&b, "Plan role (read-only; terraform plan): %d actions\n%s\n\n", len(r.Plan), PolicyJSON("TerrafyPlan", r.Plan))
	fmt.Fprintf(&b, "Apply role (terraform apply, including the plan's reads): %d actions\n%s\n\n", len(r.Apply), PolicyJSON("TerrafyApply", r.Apply))
	fmt.Fprintf(&b, "Destroy role (terraform destroy, including the plan's reads): %d actions\n%s\n", len(r.Destroy), PolicyJSON("TerrafyDestroy", r.Destroy))
	if len(r.Unmapped) > 0 {
		fmt.Fprintf(&b, "\nRequests the AWS service reference names no action for (check them by hand): %s\n", strings.Join(r.Unmapped, ", "))
	}
	b.WriteString("\nResources are \"*\": scope them to the ARNs the module creates. The emulator answers like AWS for the calls it " +
		"implements; a real account can need more (KMS for encrypted resources, iam:PassRole for roles a service assumes), so " +
		"test the role once in a real account before relying on it.\n")
	return b.String()
}
