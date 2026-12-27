---
issue: 561
type: task
section: Changed
status: done
breaking: true
title: The OCI module needs the OCI provider 10
components: [terraform]
---
## Summary

The Terraform module `exit-node-vm/oci` now needs `oracle/oci ~> 10.1` (was `~> 9.12`). A root stack that pins the
old major version cannot init. The pins in `examples/private-repo/terraform/versions.tf` agree with the modules again.

## Upgrade

Only for a site that uses the module `exit-node-vm/oci`:

1. In the root `versions.tf`, set `oci = { source = "oracle/oci", version = "~> 10.1" }`.
2. Run `terraform init -upgrade`. Commit the new `.terraform.lock.hcl`.
3. Run `terraform plan` and read it before you apply. If the plan replaces an instance, stop and open an issue.
