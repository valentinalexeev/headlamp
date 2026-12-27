# examples/xhttp-edge

XHTTP between a client and a bridge, through an HTTP edge (a reverse proxy or content delivery network). It helps
clients on restrictive networks that can reach the edge but not the bridge. The roles support it (#520). This
example covers the part that the roles do not: the edge.

```
client -> edge (TLS) -> bridge:443 -> Reality fallback -> Caddy -> xhttp-in on loopback -> exit node
```

The bridge side is in the `reality-ingress` README, section "XHTTP behind an HTTP edge". The credentials, modes,
blocks and revocation of the bridge apply to XHTTP too. node-control puts XHTTP
into the Clash profiles. With `"xhttp": true` for Happ in `enroll.json`, it also adds XHTTP links to the list of Happ.
In Happ, the person selects the XHTTP link.

## Before you start

- The edge ends the TLS session. VLESS Encryption keeps the traffic private from the edge.
- Check that the terms of your edge service permit this use.
- Uploads are slow, because the data travels in request headers. Expect about 250 KB/s.

## Steps

Do steps 1 to 3 on your workstation, in the `terraform` directory of this example.

1. Put these values in `terraform.tfvars`: `edge_hostname`, `origin_hostname`, `path` and `edge_key`.

   **WARNING:** The Terraform state contains the secrets. Protect the state. Do not commit it.

2. Add the resources of your edge service to `main.tf`. Take the settings from `local.edge`.
3. Apply the configuration:

   ```sh
   terraform init && terraform apply
   ```

4. Check the edge after it is created. Some services turn on caching or drop the query string on a new
   resource, even when you ask otherwise. Caching must be off, and the query string must reach the origin.
5. Make a VLESS Encryption pair with `xray vlessenc`. Keep one pair: the server half and the client half.
6. Add the bridge variables to the vault of the bridge:

   ```sh
   umask 077
   terraform output -raw bridge_vars > bridge-vars.yml
   ```

   Also add `xhttp_decryption` with the server half.
7. Give node-control the client half in `XHTTP_ENC_<NAME>`, for example `XHTTP_ENC_INGRESS_1`.
8. Run the `reality-ingress` and `ingress-agent` roles on the bridge.
9. Approve the bridge again in node-control. Adding XHTTP changes its fingerprint.

A new certificate on the edge can take more than 20 minutes to reach all edge servers. Until then, some requests
fail.

## Remove

1. Set `xhttp_enabled: false` for the bridge and run the two roles.
2. Approve the bridge again in node-control.
3. Remove `XHTTP_ENC_<NAME>` from node-control.
4. Run `terraform destroy`, and delete `bridge-vars.yml`.

## If it fails

| Symptom | Cause |
|---|---|
| Status 405 | The edge refuses the method. It must allow GET. |
| Status 431 | The edge's limit on request headers is too low. Lower `xhttp_max_each_post_bytes` on the bridge. |
| Certificate errors on some requests | A new certificate is not on all edge servers yet. |
| Status 502 | The edge cannot reach the origin, or sends the wrong server name. |
| Status 404 from the bridge | The path or the edge header does not match the bridge's values. |
