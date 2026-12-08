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

Do steps 1 to 4 on your workstation, in the `terraform` directory of this example.

1. Put these values in `terraform.tfvars`: `edge_hostname`, `origin_hostname`, `path`, `edge_key`, `client_id`,
   `vless_decryption` and `vless_encryption`.
2. Add the resources of your edge service to `main.tf`. Take the settings from `local.edge`.

   **WARNING:** The Terraform state contains the secrets. Protect the state. Do not commit it.

3. Apply the configuration:

   ```sh
   terraform init && terraform apply
   ```

4. Write the server configuration and copy it to the bridge with the address rules:

   ```sh
   umask 077
   terraform output -raw xray_server_config > server.json
   scp server.json ../guard.nft root@<bridge>:/root/
   ```

Do steps 5 to 9 on the bridge, as root.

5. Make a user for the extra Xray process:

   ```sh
   useradd --system --no-create-home --shell /usr/sbin/nologin xray-xhttp
   ```

   **WARNING:** Load the address rules before you start Xray. Without them, clients can reach the services of the
   bridge. If your system resolver is not `127.0.0.53`, change it in `guard.nft`.

6. Load the address rules:

   ```sh
   nft -f /root/guard.nft
   ```

7. Start Xray:

   ```sh
   systemd-run --unit=xray-xhttp -p User=xray-xhttp -p NoNewPrivileges=yes -p ProtectSystem=strict \
     -p LoadCredential=c.json:/root/server.json -p Environment=XRAY_LOCATION_ASSET=/usr/local/share/xray \
     /bin/sh -c 'exec /usr/local/bin/xray run -c "$CREDENTIALS_DIRECTORY/c.json"'
   ```

8. Add the output of `terraform output -raw caddy_snippet` to `/etc/caddy-ingress/Caddyfile`, before the last `handle`.

   **CAUTION:** An error in the Caddyfile stops the fallback site of Reality. Validate the file before the restart.

9. Validate the file, then restart Caddy:

   ```sh
   caddy validate --config /etc/caddy-ingress/Caddyfile --adapter caddyfile &&
     systemctl restart caddy-ingress
   ```

10. On your workstation, write the client profile:

    ```sh
    umask 077
    terraform output -raw client_profile > profile.yaml
    ```

11. Import `profile.yaml` into the client. An address check from the client must show the address of the bridge.

A restart of the bridge stops the extra Xray and removes the address rules. To start again, do steps 6 and 7.

## Remove

1. Delete the profile from the client.
2. On the bridge, stop the extra Xray: `systemctl stop xray-xhttp`.
3. Remove the block from the Caddyfile.
4. Restart Caddy: `systemctl restart caddy-ingress`.
5. Remove the address rules: `nft delete table inet xhttp_guard`.
6. Remove the user: `userdel xray-xhttp`.
7. Delete `/root/server.json` and `/root/guard.nft`.
8. On your workstation, run `terraform destroy`.
9. Delete `server.json` and `profile.yaml`.

## If it fails

| Symptom | Cause |
|---|---|
| Status 405 | The edge refuses the method. Check `uplinkHTTPMethod`. |
| Status 431 | Lower `upload_bytes_per_request`. |
| Certificate errors on some requests | A new certificate is not on all edge servers yet. |
| Status 502 | The edge cannot reach the origin, or sends the wrong server name. |
