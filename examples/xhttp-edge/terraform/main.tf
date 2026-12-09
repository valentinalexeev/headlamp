# XHTTP behind an HTTP edge (#520): what the edge must do, from the same values as the bridge. It creates no
# resources: add the resources of your edge service below, and take their arguments from local.edge.

terraform {
  required_version = ">= 1.5"
}

locals {
  edge = {
    public_hostname = var.edge_hostname
    origin          = "${var.origin_hostname}:443"
    origin_protocol = "https"
    origin_host     = var.origin_hostname # Host header and TLS server name
    path_prefix     = "/${var.path}"
    methods         = ["GET", "HEAD", "OPTIONS"]
    cache           = false
    keep_query      = true
    keep_headers    = true
    compression     = false
    request_headers = { (var.edge_header) = var.edge_key }
  }

  # The reality-ingress values for the bridge's host or group variables. Put the secrets in the vault.
  bridge_vars = {
    xhttp_enabled     = true
    xhttp_edge_host   = var.edge_hostname
    xhttp_path        = var.path
    xhttp_edge_header = var.edge_header
    xhttp_edge_secret = var.edge_key
  }
}

# Add the resources of your edge service here (certificate, origin, distribution, DNS record).
