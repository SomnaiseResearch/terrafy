package terraform

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const queryState = `{
  "version": 4,
  "terraform_version": "1.9.8",
  "resources": [
    {"mode": "managed", "type": "aws_security_group", "name": "web", "provider": "provider[\"registry.terraform.io/hashicorp/aws\"]",
     "instances": [{"attributes": {"id": "sg-1", "name": "web",
       "ingress": [{"from_port": 443, "to_port": 443, "protocol": "tcp", "cidr_blocks": ["0.0.0.0/0"]}],
       "tags": {"Name": "web", "Team": "edge"}}, "sensitive_attributes": []}]},
    {"mode": "managed", "type": "aws_security_group", "name": "db", "module": "module.data", "provider": "provider[\"registry.terraform.io/hashicorp/aws\"]",
     "instances": [{"attributes": {"id": "sg-2", "name": "db",
       "ingress": [{"from_port": 5432, "to_port": 5432, "protocol": "tcp", "cidr_blocks": ["10.0.0.0/16"]}],
       "tags": {"Name": "db"}}, "sensitive_attributes": []}]},
    {"mode": "managed", "type": "aws_db_instance", "name": "main", "module": "module.data", "provider": "provider[\"registry.terraform.io/hashicorp/aws\"]",
     "instances": [{"attributes": {"id": "db-1", "engine": "postgres", "instance_class": "db.t4g.micro",
       "password": "hunter2-0.0.0.0/0", "master_user_secret": [{"secret_arn": "arn:aws:secretsmanager:x"}],
       "manage_master_user_password": false},
      "sensitive_attributes": [[{"type": "get_attr", "value": "password"}]]}]},
    {"mode": "managed", "type": "random_password", "name": "db", "provider": "provider[\"registry.terraform.io/hashicorp/random\"]",
     "instances": [{"attributes": {"id": "none", "length": 24, "result": "s3cr3t-0.0.0.0/0", "bcrypt_hash": "$2a$x"}, "sensitive_attributes": []}]},
    {"mode": "managed", "type": "aws_iam_user_login_profile", "name": "ops", "provider": "provider[\"registry.terraform.io/hashicorp/aws\"]",
     "instances": [{"attributes": {"user": "ops", "password": "Pa55word", "password_length": 20,
       "settings": {"api_token": "tok-123", "region": "eu-central-1"}}, "sensitive_attributes": []}]},
    {"mode": "managed", "type": "aws_instance", "name": "app", "provider": "provider[\"registry.terraform.io/hashicorp/aws\"]",
     "instances": [
       {"index_key": 0, "attributes": {"id": "i-0", "instance_type": "t3.micro", "tags": {"Name": "app-0"}}, "sensitive_attributes": []},
       {"index_key": 1, "attributes": {"id": "i-1", "instance_type": "m5.large", "tags": {"Name": "app-1"}}, "sensitive_attributes": []}]},
    {"mode": "data", "type": "aws_ami", "name": "ubuntu", "provider": "provider[\"registry.terraform.io/hashicorp/aws\"]",
     "instances": [{"attributes": {"id": "ami-1", "name": "ubuntu"}, "sensitive_attributes": []}]}
  ]
}`

func writeQueryState(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "terraform.tfstate")
	if err := os.WriteFile(p, []byte(queryState), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestQueryStateFindsOpenSecurityGroups(t *testing.T) {
	hits, err := QueryState(writeQueryState(t), QueryOptions{Type: "aws_security_group*", Contains: "0.0.0.0/0"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Address != "aws_security_group.web" || strings.Join(hits[0].Matched, ",") != "ingress" {
		t.Fatalf("hits: %+v", hits)
	}
}

func TestQueryStateNeverShowsOrMatchesSecrets(t *testing.T) {
	path := writeQueryState(t)
	hits, err := QueryState(path, QueryOptions{Contains: "0.0.0.0/0"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hits {
		if h.Address != "aws_security_group.web" {
			t.Errorf("%s matched through a secret: %v", h.Address, h.Matched)
		}
	}
	all, err := QueryState(path, QueryOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(all)
	for _, secret := range []string{"hunter2", "s3cr3t", "$2a$x", "Pa55word", "tok-123"} {
		if strings.Contains(string(data), secret) {
			t.Errorf("the result shows %q:\n%s", secret, data)
		}
	}
	for _, kept := range []string{`"password_length":20`, `"manage_master_user_password":false`, `"region":"eu-central-1"`, `"length":24`} {
		if !strings.Contains(string(data), kept) {
			t.Errorf("%s was masked though it is no secret:\n%s", kept, data)
		}
	}
}

func TestQueryStatePicksAttributesAndAddresses(t *testing.T) {
	path := writeQueryState(t)
	hits, err := QueryState(path, QueryOptions{Type: "aws_instance", Attributes: []string{"instance_type", "tags.Name"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 || hits[0].Address != "aws_instance.app[0]" || hits[1].Attributes["instance_type"] != "m5.large" || hits[1].Attributes["tags.Name"] != "app-1" {
		t.Fatalf("hits: %+v", hits)
	}
	hits, err = QueryState(path, QueryOptions{Address: "module.data.*", Attributes: []string{"ingress.*.cidr_blocks"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 {
		t.Fatalf("module.data.* found %d objects: %+v", len(hits), hits)
	}
	if got, _ := json.Marshal(hits[1].Attributes); hits[1].Address != "module.data.aws_security_group.db" || string(got) != `{"ingress.*.cidr_blocks":[["10.0.0.0/16"]]}` {
		t.Fatalf("second hit %s: %s", hits[1].Address, got)
	}
	if hits, _ := QueryState(path, QueryOptions{Type: "aws_ami"}, nil); len(hits) != 0 {
		t.Fatalf("a data source without data=true: %+v", hits)
	}
	if hits, _ := QueryState(path, QueryOptions{Type: "aws_ami", Data: true}, nil); len(hits) != 1 || hits[0].Address != "data.aws_ami.ubuntu" {
		t.Fatalf("data source: %+v", hits)
	}
}

func TestQueryStateReadsOnlyFormat4(t *testing.T) {
	p := filepath.Join(t.TempDir(), "terraform.tfstate")
	if err := os.WriteFile(p, []byte(`{"version": 3, "modules": []}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := QueryState(p, QueryOptions{}, nil); err == nil || !strings.Contains(err.Error(), "format 3") {
		t.Fatalf("err = %v", err)
	}
}

func TestQueryStateAddressPrefixes(t *testing.T) {
	path := writeQueryState(t)
	for pattern, want := range map[string]int{"aws_instance.app": 2, "aws_instance.app[1]": 1, "aws_instance.ap": 0, "module.data": 2, "module.dat": 0, "aws_*": 4} {
		hits, err := QueryState(path, QueryOptions{Address: pattern}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(hits) != want {
			t.Errorf("address %q selects %d objects, want %d", pattern, len(hits), want)
		}
	}
}
