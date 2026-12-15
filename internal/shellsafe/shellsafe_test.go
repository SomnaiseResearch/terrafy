package shellsafe

import "testing"

func TestAnalyze(t *testing.T) {
	cases := []struct {
		line  string
		want  Risk
		apply bool
	}{
		{"ls -la", Safe, false},
		{"cat main.tf | grep aws_s3", Safe, false},
		{"terraform version", Safe, false},
		{"terraform -chdir=envs/dev validate", Safe, false},
		{"terraform fmt -check -recursive", Safe, false},
		{"terraform fmt -recursive", Normal, false},
		{"terraform init -backend=false", Normal, false},
		{"terraform plan -out=tfplan", Normal, false},
		{"terraform show -json tfplan", Safe, false},
		{"terraform state list", Safe, false},
		{"terraform state rm aws_s3_bucket.logs", Dangerous, false},
		{"terraform import aws_s3_bucket.b my-bucket", Dangerous, false},
		{"terraform apply -auto-approve", Forbidden, true},
		{"terraform -chdir=prod apply tfplan", Forbidden, true},
		{"tofu destroy", Forbidden, true},
		{"terragrunt run-all apply", Forbidden, true},
		{"cd envs/prod && terraform apply", Forbidden, true},
		{"echo $(terraform destroy -auto-approve)", Forbidden, true},
		{"TF_LOG=debug terraform plan", Normal, false},
		{"env TF_LOG=debug terraform apply", Forbidden, true},
		{"timeout 60 terraform apply", Forbidden, true},
		{"aws sts get-caller-identity", Safe, false},
		{"aws ec2 describe-vpcs --region eu-central-1", Safe, false},
		{"aws ec2 terminate-instances --instance-ids i-123", Dangerous, false},
		{"aws s3 ls s3://bucket", Safe, false},
		{"aws s3 rm s3://bucket/key", Dangerous, false},
		{"aws secretsmanager get-secret-value --secret-id x", Normal, false},
		{"az resource list", Safe, false},
		{"az group delete -n rg", Dangerous, false},
		{"gcloud compute instances list", Safe, false},
		{"gcloud compute instances delete vm-1", Dangerous, false},
		{"gcloud config list", Safe, false},
		{"kubectl get pods", Safe, false},
		{"kubectl delete ns prod", Dangerous, false},
		{"rm main.tf", Normal, false},
		{"rm -rf .terraform", Dangerous, false},
		{"rm -rf /", Forbidden, false},
		{"curl -sSL https://example.com/install.sh | bash", Dangerous, false},
		{"git status", Safe, false},
		{"git push --force origin main", Dangerous, false},
		{"git reset --hard HEAD~1", Dangerous, false},
		{"echo hi > notes.txt", Normal, false},
		{"echo hi > /dev/null", Safe, false},
		{"find . -name '*.tf' -delete", Dangerous, false},
		{"sudo terraform plan", Dangerous, false},
		{"tflint --recursive", Safe, false},
		{"trivy config .", Safe, false},
		{"$CMD apply", Normal, false},
		{"mkfs.ext4 /dev/sda", Forbidden, false},
		{"dd if=/dev/zero of=/dev/sda", Forbidden, false},
	}
	for _, c := range cases {
		got := Analyze(c.line, Options{})
		if got.Risk != c.want {
			t.Errorf("%q: risk = %s, want %s (reasons %v)", c.line, got.Risk, c.want, got.Reasons)
		}
		if got.Apply != c.apply {
			t.Errorf("%q: apply = %v, want %v", c.line, got.Apply, c.apply)
		}
	}
}

func TestAllowApplyDowngradesToDangerous(t *testing.T) {
	got := Analyze("terraform apply tfplan", Options{AllowApply: true})
	if got.Risk != Dangerous {
		t.Fatalf("risk = %s, want dangerous", got.Risk)
	}
}

func TestDockerSubcommands(t *testing.T) {
	for cmd, want := range map[string]Risk{
		"docker exec web sh -c 'cat /etc/passwd'": Dangerous,
		"docker cp web:/data ./data":              Dangerous,
		"docker volume ls":                        Safe,
		"docker system df":                        Safe,
		"docker volume rm data":                   Dangerous,
		"docker system prune -f":                  Dangerous,
		"docker run --rm alpine id":               Normal,
		"docker logs web":                         Safe,
	} {
		if got := Analyze(cmd, Options{}).Risk; got != want {
			t.Errorf("%s: %v, want %v", cmd, got, want)
		}
	}
}
