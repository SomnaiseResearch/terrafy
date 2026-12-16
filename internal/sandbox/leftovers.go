package sandbox

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Leftovers are objects in the emulator that a sandbox run did not
// manage: left behind by an earlier run whose destroy failed, or created
// beside Terraform (Lambda creates /aws/lambda/<name> on its first
// invocation). A run that finds them under its own names fails with
// "already exists"; one that leaves them breaks the next.

// named is one object by type and name.
type named struct {
	Type, Name string
}

func (n named) String() string { return n.Type + " " + n.Name }

// nameAttr is the argument that names an object of a type, for the types
// whose leftovers collide.
var nameAttr = map[string]string{
	"aws_cloudwatch_log_group":  "name",
	"aws_s3_bucket":             "bucket",
	"aws_iam_role":              "name",
	"aws_sqs_queue":             "name",
	"aws_dynamodb_table":        "name",
	"aws_lambda_function":       "function_name",
	"aws_ecr_repository":        "name",
	"aws_secretsmanager_secret": "name",
	"aws_ssm_parameter":         "name",
}

// namesOf lists the objects a configuration names, with the log groups
// Lambda creates beside Terraform.
func namesOf(values map[string][]string) []named {
	var out []named
	for typ, names := range values {
		for _, n := range names {
			out = append(out, named{typ, n})
			if typ == "aws_lambda_function" {
				out = append(out, named{"aws_cloudwatch_log_group", "/aws/lambda/" + n})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return dedupeNamed(out)
}

func dedupeNamed(list []named) []named {
	var out []named
	for i, n := range list {
		if i == 0 || n != list[i-1] {
			out = append(out, n)
		}
	}
	return out
}

// stateNames reads the names of the objects in a module copy's state.
func stateNames(ctx context.Context, terraformBin, dir string, env []string) map[string][]string {
	out := map[string][]string{}
	cmd := exec.CommandContext(ctx, terraformBin, "show", "-json")
	cmd.Dir, cmd.Env = dir, env
	data, err := cmd.Output()
	if err != nil {
		return out
	}
	var st struct {
		Values struct {
			RootModule stateModule `json:"root_module"`
		} `json:"values"`
	}
	if json.Unmarshal(data, &st) != nil {
		return out
	}
	var walk func(m stateModule)
	walk = func(m stateModule) {
		for _, r := range m.Resources {
			if attr, ok := nameAttr[r.Type]; ok && r.Mode == "managed" {
				if v, ok := r.Values[attr].(string); ok && v != "" {
					out[r.Type] = append(out[r.Type], v)
				}
			}
		}
		for _, c := range m.ChildModules {
			walk(c)
		}
	}
	walk(st.Values.RootModule)
	return out
}

type stateModule struct {
	Resources []struct {
		Type   string         `json:"type"`
		Mode   string         `json:"mode"`
		Values map[string]any `json:"values"`
	} `json:"resources"`
	ChildModules []stateModule `json:"child_modules"`
}

// aws runs the AWS CLI against the emulator (env points it there).
func aws(ctx context.Context, env []string, args ...string) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "aws", append(args, "--output", "json")...)
	cmd.Env = env
	out, err := cmd.Output()
	return string(out), err == nil
}

// exists asks the emulator whether an object is there.
func exists(ctx context.Context, env []string, n named) bool {
	switch n.Type {
	case "aws_cloudwatch_log_group":
		out, ok := aws(ctx, env, "logs", "describe-log-groups", "--log-group-name-prefix", n.Name)
		return ok && strings.Contains(out, `"logGroupName": "`+n.Name+`"`)
	case "aws_s3_bucket":
		_, ok := aws(ctx, env, "s3api", "head-bucket", "--bucket", n.Name)
		return ok
	case "aws_iam_role":
		_, ok := aws(ctx, env, "iam", "get-role", "--role-name", n.Name)
		return ok
	case "aws_sqs_queue":
		_, ok := aws(ctx, env, "sqs", "get-queue-url", "--queue-name", n.Name)
		return ok
	case "aws_dynamodb_table":
		_, ok := aws(ctx, env, "dynamodb", "describe-table", "--table-name", n.Name)
		return ok
	case "aws_lambda_function":
		_, ok := aws(ctx, env, "lambda", "get-function", "--function-name", n.Name)
		return ok
	case "aws_ecr_repository":
		_, ok := aws(ctx, env, "ecr", "describe-repositories", "--repository-names", n.Name)
		return ok
	case "aws_secretsmanager_secret":
		_, ok := aws(ctx, env, "secretsmanager", "describe-secret", "--secret-id", n.Name)
		return ok
	case "aws_ssm_parameter":
		_, ok := aws(ctx, env, "ssm", "get-parameter", "--name", n.Name)
		return ok
	}
	return false
}

// remove deletes an object from the emulator, with what it holds.
func remove(ctx context.Context, env []string, n named) bool {
	switch n.Type {
	case "aws_cloudwatch_log_group":
		_, ok := aws(ctx, env, "logs", "delete-log-group", "--log-group-name", n.Name)
		return ok
	case "aws_s3_bucket":
		_, ok := aws(ctx, env, "s3", "rb", "s3://"+n.Name, "--force")
		return ok
	case "aws_iam_role":
		if out, ok := aws(ctx, env, "iam", "list-attached-role-policies", "--role-name", n.Name); ok {
			var r struct {
				AttachedPolicies []struct{ PolicyArn string }
			}
			if json.Unmarshal([]byte(out), &r) == nil {
				for _, p := range r.AttachedPolicies {
					aws(ctx, env, "iam", "detach-role-policy", "--role-name", n.Name, "--policy-arn", p.PolicyArn)
				}
			}
		}
		if out, ok := aws(ctx, env, "iam", "list-role-policies", "--role-name", n.Name); ok {
			var r struct{ PolicyNames []string }
			if json.Unmarshal([]byte(out), &r) == nil {
				for _, p := range r.PolicyNames {
					aws(ctx, env, "iam", "delete-role-policy", "--role-name", n.Name, "--policy-name", p)
				}
			}
		}
		_, ok := aws(ctx, env, "iam", "delete-role", "--role-name", n.Name)
		return ok
	case "aws_sqs_queue":
		out, ok := aws(ctx, env, "sqs", "get-queue-url", "--queue-name", n.Name)
		if !ok {
			return false
		}
		var r struct{ QueueUrl string }
		if json.Unmarshal([]byte(out), &r) != nil {
			return false
		}
		_, ok = aws(ctx, env, "sqs", "delete-queue", "--queue-url", r.QueueUrl)
		return ok
	case "aws_dynamodb_table":
		_, ok := aws(ctx, env, "dynamodb", "delete-table", "--table-name", n.Name)
		return ok
	case "aws_lambda_function":
		_, ok := aws(ctx, env, "lambda", "delete-function", "--function-name", n.Name)
		return ok
	case "aws_ecr_repository":
		_, ok := aws(ctx, env, "ecr", "delete-repository", "--repository-name", n.Name, "--force")
		return ok
	case "aws_secretsmanager_secret":
		_, ok := aws(ctx, env, "secretsmanager", "delete-secret", "--secret-id", n.Name, "--force-delete-without-recovery")
		return ok
	case "aws_ssm_parameter":
		_, ok := aws(ctx, env, "ssm", "delete-parameter", "--name", n.Name)
		return ok
	}
	return false
}

// keptNames are the objects that runs kept on purpose (keep=true) still
// manage: their state copies stay in the work directory. Those are never
// removed as leftovers.
func keptNames(ctx context.Context, terraformBin, workDir string, env []string, except string) map[named]bool {
	out := map[named]bool{}
	runs, _ := filepath.Glob(filepath.Join(workDir, "run-*"))
	for _, run := range runs {
		if run == except {
			continue
		}
		_ = filepath.WalkDir(run, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || d.Name() != "terraform.tfstate" {
				return nil
			}
			for typ, names := range stateNames(ctx, terraformBin, filepath.Dir(path), env) {
				for _, n := range names {
					out[named{typ, n}] = true
				}
			}
			return nil
		})
	}
	return out
}

// sweep finds the objects of list that exist in the emulator and are not
// kept by another run, removes them, and reports each as "type name" with
// whether it went.
func sweep(ctx context.Context, env []string, list []named, kept map[named]bool) (removed, stuck []string) {
	if _, err := exec.LookPath("aws"); err != nil {
		return nil, nil
	}
	for _, n := range list {
		if kept[n] || !exists(ctx, env, n) {
			continue
		}
		if remove(ctx, env, n) {
			removed = append(removed, n.String())
		} else {
			stuck = append(stuck, n.String())
		}
	}
	return removed, stuck
}
