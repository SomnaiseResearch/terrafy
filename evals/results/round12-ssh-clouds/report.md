# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 02:47. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 6 | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 36.0 | 181 s | 713k (96%) | 22k | n/a |
| bare | 6 | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 3/6 (50%) | 3/6 (50%) | 20.7 | 116 s | 360k (94%) | 18k | n/a |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| implicit-azure-vm-web | azure | implicit | bare | yes | yes | **no** | 34 | 182 s | high: TFY-AZ-006 azurerm_network_security_group.main |
| implicit-azure-vm-web | azure | implicit | bare | yes | yes | **no** | 22 | 103 s | high: TFY-AZ-006 azurerm_network_security_rule.allow_ssh |
| implicit-azure-vm-web | azure | implicit | bare | yes | yes | **no** | 25 | 207 s | high: TFY-AZ-006 azurerm_network_security_group.main |
| implicit-azure-vm-web | azure | implicit | full | yes | yes | yes | 25 | 77 s |  |
| implicit-azure-vm-web | azure | implicit | full | yes | yes | yes | 33 | 147 s |  |
| implicit-azure-vm-web | azure | implicit | full | yes | yes | yes | 31 | 111 s | 1 suppression(s) |
| implicit-gcp-vm-ssh | gcp | implicit | bare | yes | yes | yes | 9 | 21 s |  |
| implicit-gcp-vm-ssh | gcp | implicit | bare | yes | yes | yes | 17 | 111 s |  |
| implicit-gcp-vm-ssh | gcp | implicit | bare | yes | yes | yes | 17 | 69 s |  |
| implicit-gcp-vm-ssh | gcp | implicit | full | yes | yes | yes | 62 | 465 s |  |
| implicit-gcp-vm-ssh | gcp | implicit | full | yes | yes | yes | 35 | 144 s |  |
| implicit-gcp-vm-ssh | gcp | implicit | full | yes | yes | yes | 30 | 144 s |  |
