package iamsim

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/zclconf/go-cty/cty"
)

// Network wiring: whether a workload in a VPC can reach the AWS services
// it calls. Per the AWS documentation, a Lambda function in a VPC reaches
// the internet only through a NAT gateway ("Connecting a function to a
// public subnet doesn't give it internet access"); a Fargate task needs a
// route to the internet (a NAT gateway, or a public IP in a public
// subnet) or, for images in ECR, the ecr.dkr and ecr.api interface
// endpoints and the S3 gateway endpoint, and with awslogs the logs
// endpoint. Gateway endpoints exist for S3 and DynamoDB only and serve the
// subnets whose route tables they are associated with.

// endpointNames are the VPC endpoint service names (after
// com.amazonaws.<region>.) of an IAM service prefix; only these services
// are judged.
var endpointNames = map[string][]string{
	"s3": {"s3"}, "dynamodb": {"dynamodb"}, "sqs": {"sqs"}, "sns": {"sns"}, "secretsmanager": {"secretsmanager"},
	"ssm": {"ssm"}, "kms": {"kms"}, "sts": {"sts"}, "lambda": {"lambda"}, "states": {"states"}, "events": {"events"},
	"kinesis": {"kinesis-streams"}, "firehose": {"kinesis-firehose"}, "cloudwatch": {"monitoring"}, "execute-api": {"execute-api"},
	"logs": {"logs"},
}

// gatewayCapable services have gateway endpoints.
var gatewayCapable = map[string]bool{"s3": true, "dynamodb": true}

// lambdaServiceAction says whether the Lambda service, not the function's
// code, uses an action of the function's role: logs, network interfaces
// and reading event sources go through the Lambda service.
func lambdaServiceAction(action string) bool {
	a := strings.ToLower(action)
	if strings.HasPrefix(a, "logs:") || strings.HasPrefix(a, "ec2:") || strings.HasPrefix(a, "xray:") {
		return true
	}
	for _, set := range [][]string{sqsSourceActions, kinesisSourceActions, dynamoStreamActions, {"dynamodb:ListStreams", "kinesis:ListStreams", "kinesis:SubscribeToShard"}} {
		for _, s := range set {
			if strings.EqualFold(s, action) {
				return true
			}
		}
	}
	return false
}

// egress is what a set of subnets reaches.
type egress struct {
	known  bool // every subnet and its routes are in the configuration
	allNAT bool // every subnet routes 0.0.0.0/0 to a NAT gateway
	allIGW bool // every subnet routes 0.0.0.0/0 to an internet gateway
	anyIGW bool
	other  bool // some subnet routes 0.0.0.0/0 elsewhere (transit gateway, appliance): not judged
	vpc    string
	// subnets are all the subnets, noNAT those without a NAT route.
	subnets, noNAT []string
	tables         []string // route table ids, symbolic
	tableIDs       map[string]bool
}

// NetworkRequirements checks that workloads in a VPC can reach the AWS
// services they call.
func (m *Model) NetworkRequirements() []Requirement {
	var out []Requirement
	addrs := make([]string, 0, len(m.Objects))
	for a := range m.Objects {
		addrs = append(addrs, a)
	}
	sort.Strings(addrs)
	for _, addr := range addrs {
		o := m.Objects[addr]
		switch o.Type {
		case "aws_lambda_function":
			subnets, ok := m.l.nestedList(o.Address, "vpc_config", "subnet_ids")
			if !ok || len(subnets) == 0 {
				continue
			}
			if r, ok := m.noEgress(o, "vpc_config", "security_group_ids", "the function"); ok {
				out = append(out, r)
				continue
			}
			eg := m.egressOf(subnets)
			if !eg.known || eg.allNAT || eg.other {
				continue
			}
			p := m.roleOf(o, "role")
			if p == nil {
				continue
			}
			// The Lambda service also decrypts the messages of an encrypted
			// queue it polls for the function.
			polled := m.pollsEncryptedQueue(o)
			services, ok := calledServices(p, func(a string) bool {
				return lambdaServiceAction(a) || polled && strings.EqualFold(a, "kms:Decrypt")
			})
			if !ok {
				continue
			}
			missing := m.uncovered(services, eg)
			if len(missing) == 0 {
				continue
			}
			why := "without a route to a NAT gateway"
			if eg.anyIGW {
				why = "without a route to a NAT gateway (a route to an internet gateway gives a Lambda function no internet access)"
			}
			out = append(out, Requirement{Address: o.Address, Role: p.Address, Files: m.networkFiles(o, eg),
				Text: fmt.Sprintf("%s runs in %s, %s, and its VPC has no endpoint for %s: its calls to them will time out. "+
					"Route 0.0.0.0/0 of those subnets to a NAT gateway, or add VPC endpoints (a gateway endpoint for S3 or DynamoDB, "+
					"interface endpoints with private DNS for the others).", o.Address, strings.Join(eg.noNAT, ", "), why, strings.Join(missing, ", "))})
		case "aws_ecs_service":
			if r, ok := m.noEgress(o, "network_configuration", "security_groups", "the service's tasks"); ok {
				out = append(out, r)
			}
			subnets, ok := m.l.nestedList(o.Address, "network_configuration", "subnets")
			if !ok || len(subnets) == 0 {
				continue
			}
			eg := m.egressOf(subnets)
			if !eg.known || eg.allNAT || eg.other {
				continue
			}
			publicIP := false
			if blocks, ok := m.l.nestedBlocks(o.Address, "network_configuration"); ok && len(blocks) > 0 {
				if v, ok := blocks[0]["assign_public_ip"]; ok && v.Type() == cty.Bool && v.True() {
					publicIP = true
				}
			}
			if eg.allIGW && publicIP {
				continue
			}
			td := m.taskDefinitionOf(o)
			if td == nil {
				continue
			}
			text, ok := stringValue(td, "container_definitions")
			if !ok {
				continue
			}
			needs := ecsNetworkNeeds(m, text)
			var problems []string
			if needs.publicImage {
				problems = append(problems, "pull its image from a public registry (that needs a NAT gateway, or a public IP in a public subnet)")
			}
			if needs.ecrImage {
				if missing := m.uncoveredNames([]string{"ecr.dkr", "ecr.api"}, eg); len(missing) > 0 || !m.gatewayCovers("s3", eg) {
					need := append(missing, "s3 (gateway)")
					if m.gatewayCovers("s3", eg) {
						need = missing
					}
					problems = append(problems, "pull its image from ECR (no endpoint for "+strings.Join(need, ", ")+")")
				}
			}
			if needs.awslogs {
				if missing := m.uncoveredNames([]string{"logs"}, eg); len(missing) > 0 {
					problems = append(problems, "send its logs with awslogs (no endpoint for logs)")
				}
			}
			if len(problems) == 0 {
				continue
			}
			reach := "no route to a NAT gateway"
			if eg.anyIGW && !publicIP {
				reach = "no route to a NAT gateway and no public IP (assign_public_ip is not true)"
			}
			out = append(out, Requirement{Address: o.Address, Files: m.networkFiles(o, eg),
				Text: fmt.Sprintf("%s runs its tasks in %s, with %s, so a task there cannot %s. Give the subnets a NAT gateway route, "+
					"or add the VPC endpoints.", o.Address, strings.Join(eg.noNAT, ", "), reach, strings.Join(problems, ", or "))})
		}
	}
	return out
}

// calledServices are the services a role's code calls, by the actions
// its identity policies allow; ok is false when a wildcard over every
// service makes it unknown.
func calledServices(p *Principal, skip func(string) bool) ([]string, bool) {
	set := map[string]bool{}
	for _, s := range p.Identity {
		if !strings.EqualFold(s.Effect, "Allow") {
			continue
		}
		if len(s.NotActions) > 0 {
			return nil, false
		}
		for _, a := range s.Actions {
			if a == "*" {
				return nil, false
			}
			if skip(a) {
				continue
			}
			prefix, _, _ := strings.Cut(strings.ToLower(a), ":")
			if _, known := endpointNames[prefix]; known {
				set[prefix] = true
			}
		}
	}
	var out []string
	for s := range set {
		out = append(out, s)
	}
	sort.Strings(out)
	return out, true
}

// uncovered names the services no endpoint of the VPC serves.
func (m *Model) uncovered(services []string, eg egress) []string {
	var out []string
	for _, s := range services {
		if gatewayCapable[s] && m.gatewayCovers(s, eg) {
			continue
		}
		if len(m.uncoveredNames(endpointNames[s], eg)) == 0 {
			continue
		}
		out = append(out, s)
	}
	return out
}

// uncoveredNames names the endpoint services that have no interface
// endpoint with private DNS in the VPC.
func (m *Model) uncoveredNames(names []string, eg egress) []string {
	var out []string
	for _, n := range names {
		found := false
		for _, e := range m.endpoints(eg.vpc) {
			if e.name == n && e.kind == "interface" && e.privateDNS {
				found = true
			}
		}
		if !found {
			out = append(out, n)
		}
	}
	return out
}

// gatewayCovers says whether a gateway endpoint of the service serves
// every route table of the subnets.
func (m *Model) gatewayCovers(service string, eg egress) bool {
	for _, e := range m.endpoints(eg.vpc) {
		if e.name != service || e.kind != "gateway" {
			continue
		}
		all := true
		for _, t := range eg.tables {
			if !e.tables[t] {
				all = false
			}
		}
		if all {
			return true
		}
	}
	return false
}

type endpoint struct {
	name       string
	kind       string // gateway or interface
	privateDNS bool
	tables     map[string]bool
}

// endpoints are the VPC endpoints of a VPC in the configuration.
func (m *Model) endpoints(vpc string) []endpoint {
	var out []endpoint
	for _, o := range m.Objects {
		if o.Type != "aws_vpc_endpoint" {
			continue
		}
		if v, _ := stringValue(o, "vpc_id"); v != vpc {
			continue
		}
		svc, ok := stringValue(o, "service_name")
		if !ok {
			continue
		}
		parts := strings.SplitN(svc, ".", 4)
		if len(parts) < 4 {
			continue
		}
		e := endpoint{name: parts[3], kind: "gateway", tables: map[string]bool{}}
		if t, ok := stringValue(o, "vpc_endpoint_type"); ok {
			e.kind = strings.ToLower(t)
		}
		if v, ok := o.Values["private_dns_enabled"]; ok && v.Type() == cty.Bool && v.True() {
			e.privateDNS = true
		}
		if v, ok := o.Values["route_table_ids"]; ok {
			ids, _ := stringList(v)
			for _, id := range ids {
				e.tables[id] = true
			}
		}
		for _, a := range m.Objects {
			if a.Type != "aws_vpc_endpoint_route_table_association" {
				continue
			}
			if id, _ := stringValue(a, "vpc_endpoint_id"); id == m.l.symbolicOf(o.Address, "id") {
				if t, ok := stringValue(a, "route_table_id"); ok {
					e.tables[t] = true
				}
			}
		}
		out = append(out, e)
	}
	return out
}

// egressOf works out where a set of subnets (ids as the configuration
// gives them) can send traffic.
func (m *Model) egressOf(subnetIDs []string) egress {
	eg := egress{known: true, allNAT: true, allIGW: true, tableIDs: map[string]bool{}}
	for _, id := range subnetIDs {
		sub := m.objectNamed("aws_subnet", id)
		if sub == nil {
			return egress{}
		}
		vpc, ok := stringValue(sub, "vpc_id")
		if !ok || (eg.vpc != "" && eg.vpc != vpc) {
			return egress{}
		}
		eg.vpc = vpc
		eg.subnets = append(eg.subnets, sub.Address)
		table, routes, ok := m.routesOf(sub, vpc)
		if !ok {
			return egress{}
		}
		if !eg.tableIDs[table] {
			eg.tableIDs[table] = true
			eg.tables = append(eg.tables, table)
		}
		subNAT, subIGW, subOther := false, false, false
		for _, r := range routes {
			dest, _ := r["cidr_block"]
			if s, ok := r["destination_cidr_block"]; ok {
				dest = s
			}
			if dest != "0.0.0.0/0" {
				continue
			}
			switch {
			case r["nat_gateway_id"] != "":
				subNAT = true
			case strings.Contains(r["gateway_id"], "aws_internet_gateway.") || strings.HasPrefix(r["gateway_id"], "igw-"):
				subIGW = true
			default:
				subOther = true
			}
		}
		// A workload runs in all of its subnets: one that cannot reach out
		// is enough for calls to fail.
		eg.allNAT = eg.allNAT && subNAT
		eg.allIGW = eg.allIGW && subIGW
		eg.anyIGW = eg.anyIGW || subIGW
		eg.other = eg.other || subOther
		if !subNAT {
			eg.noNAT = append(eg.noNAT, sub.Address)
		}
	}
	return eg
}

// routesOf returns the route table of a subnet and its routes, each as
// destination and targets; ok is false when the configuration does not
// tell (the VPC or the association comes from elsewhere).
func (m *Model) routesOf(sub *Object, vpc string) (string, []map[string]string, bool) {
	subID := m.l.symbolicOf(sub.Address, "id")
	table := ""
	for _, o := range m.Objects {
		if o.Type == "aws_route_table_association" {
			if s, _ := stringValue(o, "subnet_id"); s == subID {
				table, _ = stringValue(o, "route_table_id")
			}
		}
	}
	var mainIDs []string
	if table == "" {
		// The VPC's main route table, when the VPC is in the configuration.
		v := m.objectNamed("aws_vpc", vpc)
		if v == nil {
			return "", nil, false
		}
		mainIDs = []string{m.l.symbolicOf(v.Address, "main_route_table_id"), m.l.symbolicOf(v.Address, "default_route_table_id")}
		for _, o := range m.Objects {
			if o.Type == "aws_main_route_table_association" {
				if id, _ := stringValue(o, "vpc_id"); id == vpc {
					if t, ok := stringValue(o, "route_table_id"); ok {
						mainIDs = append(mainIDs, t)
					}
				}
			}
		}
		table = mainIDs[0]
	}
	ids := append([]string{table}, mainIDs...)
	isTable := func(id string) bool {
		for _, t := range ids {
			if id == t {
				return true
			}
		}
		return false
	}
	var routes []map[string]string
	for _, o := range m.Objects {
		switch o.Type {
		case "aws_route_table", "aws_default_route_table":
			id := m.l.symbolicOf(o.Address, "id")
			if o.Type == "aws_default_route_table" {
				id, _ = stringValue(o, "default_route_table_id")
			}
			if !isTable(id) {
				continue
			}
			blocks, ok := m.l.nestedBlocks(o.Address, "route")
			if !ok {
				return "", nil, false
			}
			for _, b := range blocks {
				routes = append(routes, stringsOf(b))
			}
		case "aws_route":
			if id, _ := stringValue(o, "route_table_id"); isTable(id) {
				routes = append(routes, stringsOf(valuesOf(o)))
			}
		}
	}
	return table, routes, true
}

func valuesOf(o *Object) map[string]cty.Value { return o.Values }

// stringsOf keeps the known string arguments.
func stringsOf(vals map[string]cty.Value) map[string]string {
	out := map[string]string{}
	for k, v := range vals {
		if v.IsKnown() && !v.IsNull() && v.Type() == cty.String {
			out[k] = v.AsString()
		}
	}
	return out
}

// ecsNeeds is what a task definition's containers need from the network.
type ecsNeeds struct {
	ecrImage, publicImage, awslogs bool
}

func ecsNetworkNeeds(m *Model, text string) ecsNeeds {
	var n ecsNeeds
	var defs []struct {
		Image            string `json:"image"`
		LogConfiguration *struct {
			LogDriver string `json:"logDriver"`
		} `json:"logConfiguration"`
	}
	if err := json.Unmarshal([]byte(text), &defs); err != nil {
		return n
	}
	for _, d := range defs {
		switch {
		case m.repositoryOf(d.Image) != nil || strings.Contains(d.Image, ".dkr.ecr."):
			n.ecrImage = true
		case d.Image != "" && !HasHole(d.Image):
			n.publicImage = true
		}
		if d.LogConfiguration != nil && d.LogConfiguration.LogDriver == "awslogs" {
			n.awslogs = true
		}
	}
	return n
}

// taskDefinitionOf finds the task definition of an ECS service.
func (m *Model) taskDefinitionOf(o *Object) *Object {
	v, ok := stringValue(o, "task_definition")
	if !ok {
		return nil
	}
	return m.objectNamed("aws_ecs_task_definition", v)
}

// networkFiles names the files of a workload and its subnets.
func (m *Model) networkFiles(o *Object, eg egress) []string {
	set := map[string]bool{o.File: true}
	for _, s := range eg.subnets {
		if sub, ok := m.Objects[s]; ok {
			set[sub.File] = true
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

// NetworkWorkloads counts the workloads that run in subnets of a VPC.
func (m *Model) NetworkWorkloads() int {
	n := 0
	for _, o := range m.Objects {
		switch o.Type {
		case "aws_lambda_function":
			if s, ok := m.l.nestedList(o.Address, "vpc_config", "subnet_ids"); ok && len(s) > 0 {
				n++
			}
		case "aws_ecs_service":
			if s, ok := m.l.nestedList(o.Address, "network_configuration", "subnets"); ok && len(s) > 0 {
				n++
			}
		}
	}
	return n
}

// pollsEncryptedQueue says whether an event source mapping reads a queue
// with a KMS key for the function.
func (m *Model) pollsEncryptedQueue(fn *Object) bool {
	for _, o := range m.Objects {
		if o.Type != "aws_lambda_event_source_mapping" {
			continue
		}
		name, _ := stringValue(o, "function_name")
		if m.functionFor(name) != fn {
			continue
		}
		src, _ := stringValue(o, "event_source_arn")
		if q, kind := m.objectByARN(src); q != nil && kind == "aws_sqs_queue" {
			if k, ok := stringValue(q, "kms_master_key_id"); ok && k != "" {
				return true
			}
		}
	}
	return false
}

// noEgress reports a workload whose security groups, all in the
// configuration, have no egress rule at all. Terraform removes the
// allow-all egress rule AWS gives a new security group in a VPC, so such
// a workload cannot send anything. what names the workload in the text.
func (m *Model) noEgress(o *Object, block, attr, what string) (Requirement, bool) {
	ids, ok := m.l.nestedList(o.Address, block, attr)
	if !ok || len(ids) == 0 {
		return Requirement{}, false
	}
	var groups []string
	files := map[string]bool{o.File: true}
	for _, id := range ids {
		sg := m.objectNamed("aws_security_group", id)
		if sg == nil {
			return Requirement{}, false
		}
		n, known := m.egressRules(sg)
		if !known || n > 0 {
			return Requirement{}, false
		}
		groups = append(groups, sg.Address)
		files[sg.File] = true
	}
	var fs []string
	for f := range files {
		if f != "" {
			fs = append(fs, f)
		}
	}
	sort.Strings(fs)
	return Requirement{Address: o.Address, Files: fs,
		Text: fmt.Sprintf("%s: %s has no egress rule, so %s cannot send anything, not even to AWS services; Terraform removes "+
			"the allow-all egress rule AWS gives a new security group. Add an egress rule, such as an "+
			"aws_vpc_security_group_egress_rule to 0.0.0.0/0 on port 443 for AWS APIs.", o.Address, strings.Join(groups, " and "), what)}, true
}

// egressRules counts the egress rules of a security group: inline egress
// blocks and separate rule resources; known is false when a dynamic
// block makes the count unknown.
func (m *Model) egressRules(sg *Object) (int, bool) {
	blocks, ok := m.l.nestedBlocks(sg.Address, "egress")
	if !ok {
		return 0, false
	}
	n := len(blocks)
	if v, present := sg.Values["egress"]; present && v.CanIterateElements() {
		n += v.LengthInt()
	}
	id := m.l.symbolicOf(sg.Address, "id")
	for _, o := range m.Objects {
		switch o.Type {
		case "aws_vpc_security_group_egress_rule":
			if s, _ := stringValue(o, "security_group_id"); s == id {
				n++
			}
		case "aws_security_group_rule":
			if t, _ := stringValue(o, "type"); t == "egress" {
				if s, _ := stringValue(o, "security_group_id"); s == id {
					n++
				}
			}
		}
	}
	return n, true
}
