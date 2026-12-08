output "edge_settings" {
  description = "What to configure on the edge."
  value       = local.edge
  sensitive   = true
}

output "xray_server_config" {
  description = "Configuration of the extra Xray process on the bridge."
  value       = jsonencode(local.server_config)
  sensitive   = true
}

output "caddy_snippet" {
  description = "Block for the bridge's Caddyfile."
  value       = local.caddy_snippet
  sensitive   = true
}

output "client_profile" {
  description = "Profile for a mihomo-based client."
  value       = yamlencode(local.client_profile)
  sensitive   = true
}
