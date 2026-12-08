# examples/xhttp-edge

A manual setup for XHTTP between a client and a bridge, through an HTTP edge (a reverse proxy or content delivery
network). It helps clients on restrictive networks that can reach the edge but not the bridge.

The roles do not support XHTTP yet (#520). This example is for a trial. A run of `reality-ingress` removes the
Caddy block.

```
client -> edge (TLS) -> bridge:443 -> Reality fallback -> Caddy -> extra Xray on loopback -> internet
```

Traffic leaves from the bridge host. It does not use the exit node.

## Before you start

- The edge ends the TLS session. Keep VLESS Encryption on.
- Check that the terms of your edge service permit this use.
- Uploads are slow, because the data travels in request headers.

## Steps

1. Put the values in `terraform/terraform.tfvars` (do not commit this file):
   `path`, `edge_key`, `client_id`, `vless_decryption`, `vless_encryption`, and your two hostnames.
2. Add the resources of your edge service to `terraform/main.tf`. Take the settings from `local.edge`.
3. `terraform init && terraform apply`. The state then contains the secrets: protect it.
4. On the bridge, write the server configuration and start it as a separate user:

   ```sh
   terraform output -raw xray_server_config > server.json   # copy to the bridge
   systemd-run --unit=xray-xhttp -p DynamicUser=yes -p LoadCredential=c.json:/root/server.json \
     -p Environment=XRAY_LOCATION_ASSET=/usr/local/share/xray \
     /bin/sh -c 'exec /usr/local/bin/xray run -c "$CREDENTIALS_DIRECTORY/c.json"'
   ```

   The live `xray` unit has address limits. Give this unit the same `IPAddressDeny` list (see
   `ansible/roles/reality-ingress/templates/xray.service.j2`), and allow your system resolver.
5. Add `terraform output -raw caddy_snippet` to `/etc/caddy-ingress/Caddyfile`, before the last `handle`. Then
   `systemctl restart caddy-ingress`.
6. `terraform output -raw client_profile > profile.yaml` and import it into the client. An address check from the
   client must show the address of the bridge.

## Remove

Delete the profile, the Caddy block, the unit and `server.json`, then `terraform destroy`.

## If it fails

| Symptom | Cause |
|---|---|
| Status 405 | The edge refuses the method. Check `uplinkHTTPMethod`. |
| Status 431 | Lower `upload_bytes_per_request`. |
| Certificate errors on some requests | A new certificate is not on all edge servers yet. |
| Status 502 | The edge cannot reach the origin, or sends the wrong server name. |
