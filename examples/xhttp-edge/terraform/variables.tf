variable "edge_hostname" {
  description = "Public name that clients connect to. It points to the HTTP edge."
  type        = string
  default     = "edge.example.com"
}

variable "origin_hostname" {
  description = "Public name of the bridge (reality-ingress ingress_host). The edge connects to it on 443."
  type        = string
  default     = "bridge.example.com"
}

variable "path" {
  description = "Random path of the XHTTP inbound, without slashes. Make it with: openssl rand -hex 12"
  type        = string
  sensitive   = true

  validation {
    condition     = can(regex("^[A-Za-z0-9]{16,64}$", var.path))
    error_message = "path must be 16 to 64 letters or digits."
  }
}

variable "edge_key" {
  description = "Secret that the edge adds to each request to the origin. Make it with: openssl rand -hex 24"
  type        = string
  sensitive   = true

  validation {
    condition     = can(regex("^[A-Za-z0-9]{32,128}$", var.edge_key))
    error_message = "edge_key must be 32 to 128 letters or digits."
  }
}

variable "client_id" {
  description = "UUID of one test client. Make it with: xray uuid"
  type        = string
  sensitive   = true
}

variable "vless_decryption" {
  description = "Server half of a VLESS Encryption pair, from: xray vlessenc"
  type        = string
  sensitive   = true
}

variable "vless_encryption" {
  description = "Client half of the same pair."
  type        = string
  sensitive   = true
}

variable "upload_bytes_per_request" {
  description = "scMaxEachPostBytes. Limited by the request header limit of the edge. Too high gives status 431."
  type        = number
  default     = 8000

  validation {
    condition     = var.upload_bytes_per_request >= 1000 && var.upload_bytes_per_request <= 12000
    error_message = "upload_bytes_per_request must be 1000 to 12000."
  }
}

variable "inbound_port" {
  description = "Loopback port of the XHTTP inbound on the bridge."
  type        = number
  default     = 18443
}
