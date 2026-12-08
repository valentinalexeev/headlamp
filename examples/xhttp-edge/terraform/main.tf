# XHTTP behind an HTTP edge: one description of the setup. It renders the settings for the edge, the bridge and a
# test client from the same values. It creates no resources: add the resources of your edge service below, and take
# their arguments from local.edge.

terraform {
  required_version = ">= 1.5"
}

locals {
  # What the edge must do.
  edge = {
    public_hostname = var.edge_hostname
    origin          = "${var.origin_hostname}:443"
    origin_protocol = "https"
    origin_host     = var.origin_hostname # Host header and TLS server name
    methods         = ["GET", "HEAD", "OPTIONS"]
    cache           = false
    keep_query      = true
    compression     = false
    request_headers = { "X-Edge-Key" = var.edge_key }
  }

  # Settings that the server and the client share.
  xhttp = {
    path                = "/${var.path}"
    mode                = "packet-up"
    uplinkHTTPMethod    = "GET"
    uplinkDataPlacement = "header"
    uplinkDataKey       = "X-Data"
    scMaxEachPostBytes  = var.upload_bytes_per_request
  }

  # A separate Xray process: the bridge agent rewrites the configuration of the main one.
  server_config = {
    log = { loglevel = "warning", access = "none" }
    inbounds = [{
      listen   = "127.0.0.1"
      port     = var.inbound_port
      protocol = "vless"
      settings = { clients = [{ id = var.client_id }], decryption = var.vless_decryption }
      streamSettings = {
        network       = "xhttp"
        xhttpSettings = merge(local.xhttp, { serverMaxHeaderBytes = 32768 })
      }
    }]
    outbounds = [
      { tag = "direct", protocol = "freedom" },
      { tag = "blocked", protocol = "blackhole" },
    ]
    routing = {
      domainStrategy = "IPOnDemand"
      rules = [{
        type        = "field"
        ip          = ["geoip:private", "100.64.0.0/10", "fd7a:115c:a1e0::/48"]
        outboundTag = "blocked"
      }]
    }
  }

  caddy_snippet = <<-EOT
    @xhttp {
    	path /${var.path}/*
    	header X-Edge-Key ${var.edge_key}
    }
    handle @xhttp {
    	reverse_proxy http://127.0.0.1:${var.inbound_port} {
    		flush_interval -1
    	}
    }
  EOT

  client_profile = {
    proxies = [{
      name               = "xhttp-edge"
      type               = "vless"
      server             = var.edge_hostname
      port               = 443
      uuid               = var.client_id
      udp                = true
      tls                = true
      network            = "xhttp"
      alpn               = ["h2"]
      servername         = var.edge_hostname
      client-fingerprint = "chrome"
      encryption         = var.vless_encryption
      xhttp-opts = {
        path                   = local.xhttp.path
        host                   = var.edge_hostname
        mode                   = local.xhttp.mode
        uplink-http-method     = local.xhttp.uplinkHTTPMethod
        uplink-data-placement  = local.xhttp.uplinkDataPlacement
        uplink-data-key        = local.xhttp.uplinkDataKey
        sc-max-each-post-bytes = tostring(var.upload_bytes_per_request)
      }
    }]
    proxy-groups = [{ name = "PROXY", type = "select", proxies = ["xhttp-edge"] }]
    rules        = ["MATCH,PROXY"]
  }
}

# Add the resources of your edge service here (certificate, origin, distribution, DNS record).
