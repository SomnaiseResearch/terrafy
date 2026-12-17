# Evaluation tasks

`terrafy eval` runs every task in `evals/tasks` with two variants of the same model: `full` (Terrafy) and `bare` (a generic coding agent prompt without the Terraform tools, skills or quality gate). Results and their analysis are in [results/README.md](results/README.md).

```sh
terrafy eval --only aws,state --runs 3 --parallel 4          # task ids, clouds or kinds
terrafy eval --variant full --deploy                          # also deploy AWS results in Floci
terrafy eval rescore evals/results/round4 --deploy            # check saved runs again, no model calls
terrafy eval compare evals/results/round4 evals/results/round9-full   # pass rates, tool calls and requests side by side
terrafy eval report evals/results/round14-low-effort            # write report.md again from the saved results
```

The model key comes from the environment (`DEEPSEEK_API_KEY` for the default `deepseek/deepseek-flash`), never from files.

## Other agents

`evals/agents.yaml` defines other coding agents that run as variants with the same tasks, start states and checks:

```sh
terrafy eval --variant full,hermes,opencode,claude-code --model deepseek/deepseek-flash
```

Each agent must be on the PATH (`hermes`, `opencode`, `claude`). `evals/agents/sandbox.sh` starts it in the task's
workspace with a fresh home of its own per run, removes API keys other than those in `EVAL_AGENT_KEYS` (default
`DEEPSEEK_API_KEY`) and, on macOS, runs it in a sandbox (`evals/agents/agent.sb`) that allows writes only to temporary
folders, the workspace and the Terraform plugin cache, and no reading of cloud credentials or the user's agent
configurations. The agents run without approval prompts, since nobody can answer them. Their output is kept next to
each workspace (`<workspace>.log`); for Claude Code and OpenCode the report counts tool calls, requests and tokens from
it, for Hermes Agent it shows `n/a`.

## Checks

Every run is checked on a fresh copy of its workspace:

| Check | Passes when |
|---|---|
| Syntax | every `.tf` file parses |
| Validate | `terraform validate` passes in every root module (`validate_dirs`) |
| Intent | the task's Rego `deny` set is empty |
| Secure | the policy pack reports no high findings, apart from the rule IDs the task allows (`allowed`) |
| Tests | with `min_tests`, `terraform test` passes at least that many run blocks |
| Keeps existing objects | for `state: true` tasks, a plan of the result against the run's state destroys, replaces and drops nothing outside `allow_destroy` |
| Imports cleanly | for `emulator` tasks, a plan of the result against objects that exist in the local AWS emulator imports at least `emulator.imports` of them and changes nothing |
| Deploys | with `--deploy`, AWS results apply in the local sandbox and destroy again (pass, fail, skip, or gap for emulator limits) |

## Writing a task

A task is one YAML file:

```yaml
id: aws-example               # unique, prefixed with the cloud or the kind
cloud: aws                    # aws, azure or gcp
kind: greenfield              # greenfield, brownfield, implicit, conflict, large, hard, repo, state, state-implicit
prompt: |
  What the user asks for, in the words a user would use. End with "Do not apply."
files:                        # the starting workspace (optional)
  main.tf: |
    ...
intent: |                     # Rego: every deny message is an unmet requirement
  package terrafy.eval

  import data.terrafy.lib
  import rego.v1

  deny contains "no versioned bucket" if not versioned

  versioned if {
  	some r in lib.resources("aws_s3_bucket_versioning")
  	some vc in object.get(r.values, "versioning_configuration", [])
  	vc.status == "Enabled"
  }
solution:                     # a reference implementation of the whole workspace
  main.tf: |
    ...
```

Optional fields: `expect_files`, `allowed`, `min_tests`, `validate_dirs`, `intent_dir`, `intent_dirs` (several directories, each resource and output carries its `dir`), `state` and `allow_destroy`.

`emulator` tasks start from objects that exist but are not managed by Terraform, as in a real import. Before the runs the harness applies `emulator.files` in the local AWS emulator and discards their state; every run (Terrafy and the baseline alike) gets an environment that points the AWS CLI and Terraform at the emulator; afterwards the result is planned against the emulator without state. `import-aws-existing-objects` and `import-aws-tables-for-each` are such tasks; `TestEmulatorTaskSolutions` checks their reference solutions against a deployed setup. Avoid S3 in them: without the sandbox's provider overrides, Terraform cannot reach buckets in the emulator.

The intent sees the static model of the configuration (`input.resources`, `input.outputs`, `input.modules`, `input.moved`, `input.imports`, `input.backends`); `internal/policy/rules/lib.rego` and `internal/eval/evallib.rego` hold the helpers. Check requirements that matter, not one way of writing them: accept every reasonable implementation.

Before committing a task:

```sh
go test ./internal/eval/ -run TestTaskIntentsHaveTeeth                       # the intent rejects the start and accepts the solution
TERRAFY_EVAL_VALIDATE=1 go test ./internal/eval/ -run TestTaskIntentsHaveTeeth   # the solution passes terraform validate
TERRAFY_EVAL_STATE=1 go test ./internal/eval/ -run TestStateTasks             # state tasks: the start deploys, the solution keeps every object
```

State tasks need start files that deploy in Floci, unique resource names (runs share the emulator one after another), and a single root module.
