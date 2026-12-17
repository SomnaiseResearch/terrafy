---
name: policy-authoring
description: "Turn a team rule (tags, naming, allowed regions, approved modules, forbidden resource types) into a Rego policy that Terrafy's gate enforces, with a test fixture."
---
# Writing a team policy

Team rules belong in Rego, where the quality gate enforces them on every change, not in a prompt.

1. Ask where the rule should live: `~/.terrafy/policies` (only this user) or a project directory such as `.terrafy/policies` listed in `[policy] dirs` (the whole team, after they trust the project).
2. Write one file per topic, package `terrafy.rules.<team>`, with a `findings` set. Use the helpers of `data.terrafy.lib` (see docs/policies.md):

```rego
package terrafy.rules.acme

import data.terrafy.lib
import rego.v1

approved_regions := {"eu-central-1", "eu-west-1"}

findings contains f if {
	some p in input.providers
	p.name == "aws"
	region := object.get(p.values, "region", "")
	region != ""
	not region in approved_regions
	f := {"id": "ACME-002", "address": p.address, "type": "provider", "file": p.file, "line": p.line,
		"severity": "high", "profile": "baseline", "title": sprintf("Region %s is not approved", [region]),
		"fix": "Use eu-central-1 or eu-west-1."}
}
```

3. What the policy sees (`input`): `resources` (address, type, mode, file, line, values, unknown, refs, source), `providers`, `modules` (name, source, args), `outputs`, `moved`, `imports`, `backends`. `values` holds what is known without a plan (literals, variable defaults, locals); `unknown` lists arguments known only after apply; `refs` maps arguments to the addresses they reference; `source` keeps the expression text of unknown arguments.
4. Pick the severity by consequence: `high` or `critical` blocks the gate, `medium` and `low` are notes. Write the fix as an instruction.
5. Prove it: fixture directories next to the policy, one that breaks the rule and one that keeps it, then run `tf_policy_test` with both as cases (the first expects the rule's id, the second none) until every case passes. Compile errors come with file and line.
6. If `tf_policy_test` says the gate does not run the directory yet, add it to `[policy] dirs` in `.terrafy/config.toml` (or tell the user to put the files in `~/.terrafy/policies`).
7. Never write a rule that only silences a finding of another scanner; that is what `terrafy:ignore` with a reason is for.
