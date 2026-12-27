---
issue: 566
type: fix
section: Fixed
status: done
title: The default tailguard image has the peer agent
components: [tailguard, ansible]
---
## Summary

The role `tailguard` (`tailguard_image`) and `apps/tailguard/docker-compose.yml` use the image 0.23.1 (was 0.22.0). The
image 0.22.0 has no peer agent, so `tailguard_peer_agent_enabled` and `COMPOSE_PROFILES=peer-agent` did not work with it.

## Upgrade

Only for a site with tailguard:

1. Deploy headscale v0.29.8 first. The new image contains Tailscale 1.106.4.
2. If your site sets `tailguard_image`, or has its own copy of the compose file, set the image to 0.23.1.
3. Run the role, or `docker compose pull && docker compose up -d`. This starts the containers again, so the WireGuard
   clients lose the connection for a short time.
