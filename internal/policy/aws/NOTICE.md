# Origin of the AWS checks

The authors of *An Empirical Comparison of Security Feedback Workflows for LLM-Generated Terraform: Policy Conformance, Plan Success, and Effort* supplied these rules in the Terraform Security Feedback Replication package, revision `489bec4f9dff946acb0734437176f05abd40fd20`. See the accompanying [MIT license](LICENSE).

The 80 Rego modules retain their executable logic. Terra omits comment headers and restricts the catalog to identifiers, trigger types, severity and criterion names. The research package maps 51 checks to the CIS AWS Foundations Benchmark v7.0.0. Another 29 check additional hardening. The authors identify CIS material as subject to separate usage terms. Terra does not include the benchmark document, descriptive control files or the study's model output.

The test fixtures in ../testdata/cases.json come from the same package. One synthetic key pattern is generated at test time and another literal fixture uses a short test value. Attribution for research data follows [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). The original test oracle accepts additional reported failures beyond the required criteria.

Terra selects controls from managed AWS resource types present after the proposed change. Research assignments based on a benchmark task are separate. A missing resource may be outside the scope of a plan. The results are prompts for review and cannot certify a deployed account.
