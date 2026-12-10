output "edge_settings" {
  description = "What to configure on the edge."
  value       = local.edge
  sensitive   = true
}

output "bridge_vars" {
  description = "reality-ingress variables for the bridge. xhttp_decryption is not here: make it with xray vlessenc."
  value       = yamlencode(local.bridge_vars)
  sensitive   = true
}
