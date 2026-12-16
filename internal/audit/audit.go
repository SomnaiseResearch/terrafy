// Package audit reads who changed a cloud object from the cloud's own
// audit log, read-only through the cloud CLIs: AWS CloudTrail, the Azure
// Activity Log and Google Cloud's Admin Activity audit logs. It names the
// person or role, the operation, the time and the client, so drift comes
// with its author.
package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Event is one change to a cloud object.
type Event struct {
	Time time.Time `json:"time"`
	// Who is the principal: an IAM ARN, a user principal name or an email.
	Who string `json:"who"`
	// Action is the API operation.
	Action string `json:"action"`
	// Via is the client: console, AWS CLI, Terraform, an SDK.
	Via string `json:"via"`
	// From is the source address, when the log has one.
	From string `json:"from,omitempty"`
}

// ByTerraform reports whether Terraform or OpenTofu made the change.
func (e Event) ByTerraform() bool { return e.Via == "Terraform" || e.Via == "OpenTofu" }

// String renders the event in one line.
func (e Event) String() string {
	s := fmt.Sprintf("%s via %s, %s on %s", e.Who, e.Via, e.Action, e.Time.UTC().Format("2006-01-02 15:04 UTC"))
	if e.From != "" {
		s += " from " + e.From
	}
	return s
}

// Run executes a read-only cloud CLI command and returns its output.
type Run func(ctx context.Context, args []string) ([]byte, error)

// Query names one object.
type Query struct {
	Cloud string // aws, azure or gcp
	// Names are what the log may know the object by, tried in order: AWS
	// resource names and IDs (sg-123, a bucket name, an ARN), an Azure
	// resource ID, a Google Cloud resource name.
	Names   []string
	Region  string // AWS
	Profile string // AWS
	Project string // Google Cloud
	// Days to look back: CloudTrail's event history keeps 90, the Azure
	// Activity Log 90, Google Cloud's activity logs 400.
	Days int
}

// CloudOf returns the cloud of a resource type: aws, azure, gcp or "".
func CloudOf(resourceType string) string {
	switch {
	case strings.HasPrefix(resourceType, "aws_"):
		return "aws"
	case strings.HasPrefix(resourceType, "azurerm_") || strings.HasPrefix(resourceType, "azapi_"):
		return "azure"
	case strings.HasPrefix(resourceType, "google_"):
		return "gcp"
	}
	return ""
}

// NamesFrom picks what the audit log may know an object by from its
// recorded attributes.
func NamesFrom(cloud string, values map[string]any) []string {
	var keys []string
	switch cloud {
	case "aws":
		keys = []string{"id", "name", "bucket", "function_name", "arn"}
	case "azure":
		keys = []string{"id"}
	case "gcp":
		keys = []string{"id", "self_link", "name"}
	}
	var out []string
	seen := map[string]bool{}
	for _, k := range keys {
		s, ok := values[k].(string)
		if !ok || s == "" || seen[s] {
			continue
		}
		if cloud == "gcp" && strings.HasPrefix(s, "https://") {
			// A self link: the log names the path after the API version.
			if i := strings.Index(s, "/projects/"); i >= 0 {
				s = s[i+1:]
			}
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// Changes returns the changes the cloud's audit log records for the
// object, newest first. It tries each name until one has events.
func Changes(ctx context.Context, run Run, q Query) ([]Event, error) {
	if q.Days <= 0 {
		q.Days = 90
	}
	var lastErr error
	for _, name := range q.Names {
		args, parse := command(q, name)
		if args == nil {
			return nil, fmt.Errorf("no audit log for cloud %q", q.Cloud)
		}
		out, err := run(ctx, args)
		if err != nil {
			lastErr = err
			continue
		}
		events, err := parse(out)
		if err != nil {
			lastErr = err
			continue
		}
		if len(events) > 0 {
			sort.SliceStable(events, func(i, j int) bool { return events[i].Time.After(events[j].Time) })
			return events, nil
		}
	}
	return nil, lastErr
}

// LastOutside returns the newest change Terraform did not make: the
// likely author of drift.
func LastOutside(events []Event) (Event, bool) {
	for _, e := range events {
		if !e.ByTerraform() {
			return e, true
		}
	}
	return Event{}, false
}

// Command returns the CLI command that reads the log for one name, nil for
// an unknown cloud.
func Command(q Query, name string) []string {
	if q.Days <= 0 {
		q.Days = 90
	}
	args, _ := command(q, name)
	return args
}

func command(q Query, name string) ([]string, func([]byte) ([]Event, error)) {
	switch q.Cloud {
	case "aws":
		args := []string{"aws", "cloudtrail", "lookup-events", "--lookup-attributes", "AttributeKey=ResourceName,AttributeValue=" + name,
			"--start-time", time.Now().Add(-time.Duration(q.Days) * 24 * time.Hour).UTC().Format(time.RFC3339), "--max-results", "50", "--output", "json"}
		if q.Region != "" {
			args = append(args, "--region", q.Region)
		}
		if q.Profile != "" {
			args = append(args, "--profile", q.Profile)
		}
		return args, parseCloudTrail
	case "azure":
		days := min(q.Days, 90)
		return []string{"az", "monitor", "activity-log", "list", "--resource-id", name, "--offset", strconv.Itoa(days) + "d", "-o", "json"}, parseActivityLog
	case "gcp":
		filter := `logName:"cloudaudit.googleapis.com%2Factivity" AND protoPayload.resourceName:"` + name + `"`
		args := []string{"gcloud", "logging", "read", filter, "--freshness", strconv.Itoa(q.Days) + "d", "--limit", "50", "--format", "json"}
		if q.Project != "" {
			args = append(args, "--project", q.Project)
		}
		return args, parseGCPAudit
	}
	return nil, nil
}

// parseCloudTrail reads aws cloudtrail lookup-events output; read-only
// events are left out.
func parseCloudTrail(out []byte) ([]Event, error) {
	var resp struct {
		Events []struct {
			EventName       string          `json:"EventName"`
			EventTime       json.RawMessage `json:"EventTime"`
			ReadOnly        string          `json:"ReadOnly"`
			Username        string          `json:"Username"`
			CloudTrailEvent string          `json:"CloudTrailEvent"`
		} `json:"Events"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		return nil, fmt.Errorf("CloudTrail answer: %w", err)
	}
	var events []Event
	for _, ev := range resp.Events {
		if ev.ReadOnly == "true" {
			continue
		}
		var detail struct {
			UserIdentity struct {
				Type, ARN, UserName string
				InvokedBy           string `json:"invokedBy"`
			} `json:"userIdentity"`
			UserAgent   string `json:"userAgent"`
			SourceIP    string `json:"sourceIPAddress"`
			ReadOnly    *bool  `json:"readOnly"`
			FromConsole string `json:"sessionCredentialFromConsole"`
		}
		_ = json.Unmarshal([]byte(ev.CloudTrailEvent), &detail)
		if detail.ReadOnly != nil && *detail.ReadOnly {
			continue
		}
		who := detail.UserIdentity.ARN
		if who == "" {
			who = ev.Username
		}
		if who == "" && detail.UserIdentity.InvokedBy != "" {
			who = detail.UserIdentity.InvokedBy
		}
		via := awsClient(detail.UserAgent)
		if detail.FromConsole == "true" {
			via = "console"
		}
		from := detail.SourceIP
		if strings.Contains(from, "amazonaws.com") {
			from = "" // an AWS service, not an address
		}
		events = append(events, Event{Time: parseTime(ev.EventTime), Who: who, Action: ev.EventName, Via: via, From: from})
	}
	return events, nil
}

// awsClient names the client of a CloudTrail user agent.
func awsClient(ua string) string {
	l := strings.ToLower(ua)
	switch {
	case strings.Contains(l, "opentofu"):
		return "OpenTofu"
	case strings.Contains(l, "terraform/") || strings.Contains(l, "terraform-provider-") || strings.Contains(l, "hashicorp/"):
		return "Terraform"
	case strings.Contains(l, "pulumi"):
		return "Pulumi"
	case strings.Contains(l, "cloudformation.amazonaws.com"):
		return "CloudFormation"
	case strings.Contains(l, "console.amazonaws.com") || strings.HasPrefix(l, "signin.amazonaws.com") || strings.Contains(l, "console.aws.amazon.com"):
		return "console"
	case strings.HasPrefix(l, "aws-cli/"):
		return "AWS CLI"
	case strings.Contains(l, "boto3/") || strings.Contains(l, "botocore/"):
		return "SDK (Python)"
	case strings.Contains(l, "aws-sdk-go"):
		return "SDK (Go)"
	case strings.Contains(l, "aws-sdk-java"):
		return "SDK (Java)"
	case strings.Contains(l, "aws-sdk-js") || strings.Contains(l, "aws-sdk-nodejs"):
		return "SDK (JavaScript)"
	case strings.HasSuffix(l, ".amazonaws.com"):
		return "AWS service " + ua
	case ua == "":
		return "unknown client"
	}
	return firstWord(ua)
}

// azureApps are the well-known application IDs of Microsoft's own
// clients in Azure Activity Log claims.
var azureApps = map[string]string{
	"c44b4083-3bb0-49c1-b47d-974e53cbdf3c": "the Azure portal",
	"04b07795-8ddb-461a-bbee-02f9e1bf7b46": "the Azure CLI (or a tool signed in through it)",
	"1950a258-227b-4e31-a9cf-717495945fc2": "Azure PowerShell",
}

// parseActivityLog reads az monitor activity-log list output: succeeded
// writes, deletes and actions.
func parseActivityLog(out []byte) ([]Event, error) {
	var entries []struct {
		Caller         string `json:"caller"`
		EventTimestamp string `json:"eventTimestamp"`
		OperationName  struct {
			Value string `json:"value"`
		} `json:"operationName"`
		Status struct {
			Value string `json:"value"`
		} `json:"status"`
		HTTPRequest *struct {
			ClientIPAddress string `json:"clientIpAddress"`
		} `json:"httpRequest"`
		Claims map[string]string `json:"claims"`
	}
	if err := json.Unmarshal(out, &entries); err != nil {
		return nil, fmt.Errorf("Activity Log answer: %w", err)
	}
	var events []Event
	for _, e := range entries {
		op := strings.ToLower(e.OperationName.Value)
		if e.Status.Value != "Succeeded" || !(strings.HasSuffix(op, "/write") || strings.HasSuffix(op, "/delete") || strings.HasSuffix(op, "/action")) {
			continue
		}
		via := "unknown client"
		if app := e.Claims["appid"]; app != "" {
			if name, ok := azureApps[app]; ok {
				via = name
			} else {
				via = "application " + app
			}
		}
		ev := Event{Time: parseTime(json.RawMessage(strconv.Quote(e.EventTimestamp))), Who: e.Caller, Action: e.OperationName.Value, Via: via}
		if e.HTTPRequest != nil {
			ev.From = e.HTTPRequest.ClientIPAddress
		}
		events = append(events, ev)
	}
	return events, nil
}

// parseGCPAudit reads gcloud logging read output of Admin Activity audit
// logs, which hold only changes.
func parseGCPAudit(out []byte) ([]Event, error) {
	var entries []struct {
		Timestamp    string `json:"timestamp"`
		ProtoPayload struct {
			MethodName         string `json:"methodName"`
			AuthenticationInfo struct {
				PrincipalEmail string `json:"principalEmail"`
			} `json:"authenticationInfo"`
			RequestMetadata struct {
				CallerIP        string `json:"callerIp"`
				CallerUserAgent string `json:"callerSuppliedUserAgent"`
			} `json:"requestMetadata"`
		} `json:"protoPayload"`
	}
	if err := json.Unmarshal(out, &entries); err != nil {
		return nil, fmt.Errorf("audit log answer: %w", err)
	}
	var events []Event
	for _, e := range entries {
		p := e.ProtoPayload
		events = append(events, Event{
			Time: parseTime(json.RawMessage(strconv.Quote(e.Timestamp))), Who: p.AuthenticationInfo.PrincipalEmail,
			Action: p.MethodName, Via: gcpClient(p.RequestMetadata.CallerUserAgent), From: p.RequestMetadata.CallerIP,
		})
	}
	return events, nil
}

func gcpClient(ua string) string {
	l := strings.ToLower(ua)
	switch {
	case strings.Contains(l, "opentofu"):
		return "OpenTofu"
	case strings.Contains(l, "terraform/") || strings.Contains(l, "terraform-provider-google"):
		return "Terraform"
	case strings.Contains(l, "pulumi"):
		return "Pulumi"
	case strings.Contains(l, "google-cloud-sdk") || strings.Contains(l, "gcloud"):
		return "gcloud"
	case strings.Contains(l, "mozilla/"):
		return "console"
	case ua == "":
		return "unknown client"
	}
	return firstWord(ua)
}

func firstWord(s string) string {
	if i := strings.IndexAny(s, " ;("); i > 0 {
		s = s[:i]
	}
	if len(s) > 40 {
		s = s[:40]
	}
	return s
}

// parseTime reads an ISO 8601 time, or seconds since 1970 as the AWS CLI
// version 1 prints them.
func parseTime(raw json.RawMessage) time.Time {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05Z07:00", "2006-01-02T15:04:05.999999Z07:00"} {
			if t, err := time.Parse(layout, s); err == nil {
				return t
			}
		}
		return time.Time{}
	}
	var f float64
	if json.Unmarshal(raw, &f) == nil {
		return time.Unix(int64(f), 0).UTC()
	}
	return time.Time{}
}
