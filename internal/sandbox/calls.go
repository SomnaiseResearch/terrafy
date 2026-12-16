package sandbox

import (
	"bufio"
	"os"
	"regexp"
	"sort"
	"strings"
)

// APICall is one AWS API request the provider made in the sandbox.
type APICall struct {
	// Service is the AWS SDK's service ID: S3, EC2, CloudWatch Logs.
	Service   string `json:"service"`
	Operation string `json:"operation"`
	// Phase is plan (reading and planning, which every plan and apply
	// does), apply (creating and changing) or destroy.
	Phase string `json:"phase"`
	// ResourceType is the Terraform type the call was made for, when the
	// provider says.
	ResourceType string `json:"resource_type,omitempty"`
}

// callsEnv makes the AWS provider log every request it sends to path:
// its debug log names the service, the operation and the provider RPC.
func callsEnv(env []string, path string) []string {
	return append(append([]string{}, env...), "TF_LOG_PROVIDER=DEBUG", "TF_LOG_PATH="+path)
}

// readCalls reads the requests from a provider debug log. stage is the
// command that wrote it: apply, plan or destroy. Requests made while
// reading or planning count as plan, whatever the command; changes count
// as the command's.
func readCalls(path, stage string) []APICall {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []APICall
	flush := func(record string) {
		if !strings.Contains(record, "HTTP Request Sent") {
			return
		}
		fields := logFields(strings.ReplaceAll(record, "\n", " "))
		svc, op := fields["aws.service"], fields["aws.operation"]
		if m := fields["rpc.method"]; m != "" {
			// aws-sdk-go-base names a request Service/Operation.
			svc, op, _ = strings.Cut(m, "/")
		}
		if svc == "" || op == "" {
			return
		}
		phase := "plan"
		if fields["tf_rpc"] == "ApplyResourceChange" && stage != "plan" {
			phase = stage
		}
		out = append(out, APICall{Service: svc, Operation: op, Phase: phase, ResourceType: fields["tf_resource_type"]})
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 16<<20)
	var record strings.Builder
	for sc.Scan() {
		line := sc.Text()
		// A record starts with its time; values with line breaks continue
		// it on the next lines.
		if logStart.MatchString(line) {
			flush(record.String())
			record.Reset()
		}
		record.WriteString(line)
		record.WriteByte('\n')
	}
	flush(record.String())
	return out
}

var logStart = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d`)

// logFields reads the key=value pairs of an hclog line; values with
// spaces are quoted.
func logFields(line string) map[string]string {
	out := map[string]string{}
	i := 0
	for i < len(line) {
		eq := strings.IndexByte(line[i:], '=')
		if eq < 0 {
			break
		}
		eq += i
		start := strings.LastIndexByte(line[i:eq], ' ')
		key := line[i:eq]
		if start >= 0 {
			key = line[i+start+1 : eq]
		}
		j := eq + 1
		var val string
		if j < len(line) && line[j] == '"' {
			end := j + 1
			for end < len(line) && !(line[end] == '"' && line[end-1] != '\\') {
				end++
			}
			val = strings.ReplaceAll(line[j+1:min(end, len(line))], `\"`, `"`)
			i = end + 1
		} else {
			end := strings.IndexByte(line[j:], ' ')
			if end < 0 {
				end = len(line) - j
			}
			val = line[j : j+end]
			i = j + end
		}
		out[key] = val
	}
	return out
}

// uniqueCalls keeps one call per service, operation and phase, sorted.
func uniqueCalls(calls []APICall) []APICall {
	seen := map[string]bool{}
	var out []APICall
	for _, c := range calls {
		k := c.Phase + "|" + c.Service + "|" + c.Operation
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Service != out[j].Service {
			return out[i].Service < out[j].Service
		}
		if out[i].Operation != out[j].Operation {
			return out[i].Operation < out[j].Operation
		}
		return out[i].Phase < out[j].Phase
	})
	return out
}
