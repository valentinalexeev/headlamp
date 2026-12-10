variable "edge_hostname" {
  description = "Public name that clients connect to. It points to the HTTP edge. The role's xhttp_edge_host."
  type        = string
}

variable "origin_hostname" {
  description = "Public name of the bridge (reality-ingress ingress_host). The edge connects to it on 443."
  type        = string
}

variable "path" {
  description = "Path of the XHTTP inbound, without slashes (the role's xhttp_path). Make it with: openssl rand -hex 12"
  type        = string
  sensitive   = true

  validation {
    condition     = can(regex("^[A-Za-z0-9]{16,64}$", var.path))
    error_message = "path must be 16 to 64 letters or digits."
  }
}

variable "edge_key" {
  description = "Secret that the edge adds to each request (the role's xhttp_edge_secret). Make it with: openssl rand -hex 24"
  type        = string
  sensitive   = true

  validation {
    condition     = can(regex("^[A-Za-z0-9]{32,128}$", var.edge_key))
    error_message = "edge_key must be 32 to 128 letters or digits."
  }
}

variable "edge_header" {
  description = "Header that carries edge_key (the role's xhttp_edge_header)."
  type        = string
  default     = "X-Edge-Key"
}
