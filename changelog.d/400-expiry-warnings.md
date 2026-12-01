---
issue: 400
type: feature
section: Added
status: done
title: node-control warns about expiring nodes and recovery keys
components: [node-control]
pr: 499
---
## Summary

The Overview shows attention items for nodes that expire in 14 days or less. It also shows items for untagged
infrastructure nodes with an expiry date, and for recovery keys that expire in 14 days or less. The warnings are read
only and on by default. `TAILNET_INFRA_NODES` names more infrastructure nodes. `TAILNET_RECOVERY_KEY_TAGS` sets the
recovery key tags (default `tag:exit,tag:tailguard`, `off` turns them off). See "Expiry warnings" in the node-control
manual.
