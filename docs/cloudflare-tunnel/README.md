# Cloudflare Tunnel (Zero Trust)

Publish containers on subdomains of a Cloudflare zone, without opening ports
on the host. Portainer creates the tunnel, starts the `cloudflared`
connector and manages the hostnames (tunnel ingress rules and DNS records).

```
visitor → Cloudflare ⇄ (outbound connection) ⇄ cloudflared-portainer → my-app:8080
```

## Requirements

- A domain (zone) managed by Cloudflare.
- An API token with exactly two policies:

| Policy  | Include                       | Permissions                      |
| ------- | ----------------------------- | -------------------------------- |
| Account | your account                  | **Cloudflare Tunnel: Edit**      |
| Zone    | **Specific zone** > your zone | **DNS: Edit** and **Zone: Read** |

> The DNS permission only exists in the **Zone** policy. Checking DNS inside
> the account policy is not enough and makes the validation fail with error 9109.

![Final token policies](images/12-token-politicas-final.png)

## Setup

1. **Account ID and Zone ID**: in the Cloudflare dashboard, open
   **Domains**, click the domain and copy both IDs from the **API** block of
   the overview page. The Zone ID is also available from the `⋯` menu of
   the domain (**Copy zone ID**).

   ![Copy zone ID](images/07-zone-id.png)

2. **API token**: **Profile > API Tokens > Create token > Create custom
   token**, with the two policies above. Copy the value, it is only shown
   once.

3. **Save**: in Portainer, go to **Settings > Cloudflare Tunnel (Zero
   Trust)**, fill in the token, Account ID and Zone ID, leave **Tunnel ID**
   empty and click **Save and validate**. Portainer checks the token, the
   zone and its DNS records, then creates a remotely-managed tunnel named
   `portainer`.

   To reuse an existing tunnel instead, paste its ID. It must be remotely
   managed (created from the dashboard, not with
   `cloudflared tunnel create`).

4. **Start the connector**: in the **Tunnel connector** block, pick the
   Docker environment and click **Start connector**. Portainer pulls
   `cloudflare/cloudflared`, creates the `cloudflared-net` network and starts
   the `cloudflared-portainer` container with the tunnel token. The status
   switches to **Connected** within a few seconds.

   ![Tunnel healthy in Cloudflare](images/09-tunel-conectado.png)

## Publishing

- **From a container**: open the container details page and use the
  **Cloudflare Tunnel** block (subdomain, port inside the container, http or
  https). With **Join "cloudflared-portainer" to this container's network**
  enabled, Portainer makes sure the connector and the container share a
  user-defined network: it joins the connector to the container network, or
  the container to `cloudflared-net` when the container is only on the
  default bridge network.
- **From the Cloudflare Tunnel page** (**Administration > Cloudflare
  Tunnel**): shows every hostname → tunnel → destination with the container
  status. Click a route to change its destination or remove it. **New route**
  accepts a container and port, or a custom destination reachable from the
  connector (`http://192.168.0.10:3000`, `https://…`, `tcp://`, `ssh://`,
  `rdp://`). For HTTPS origins with a self-signed certificate, enable
  **Ignore the destination certificate** (`noTLSVerify`).

Removing a route deletes its ingress rule and the CNAME record pointing to
the tunnel. Records that point elsewhere are never modified.

## Limitations

- One tunnel per Portainer instance. With several agent environments, only
  the host running the connector can be published by container name; other
  hosts can be published with a custom `http://<host-ip>:<port>` route if the
  connector host can reach them.
- Containers using `network_mode: host` cannot be published by name.
- A container recreated outside Portainer (for example by
  `docker compose up`) loses networks added at runtime. Declare the network
  in the compose file to make it permanent:

  ```yaml
  services:
    app:
      networks: [default, cloudflared-net]

  networks:
    cloudflared-net:
      external: true
  ```

## Troubleshooting

| Error                                                                                          | Cause and fix                                                                                                                                                                                    |
| ---------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `Unauthorized to access requested resource (code 9109)` or `Authentication error (code 10000)` | The token lacks a permission, usually the **Zone** policy with **DNS: Edit**, or the zone in the token is not the one of the Zone ID. Edit the token (its value does not change) and save again. |
| Tunnel name already exists                                                                     | A tunnel named `portainer` already exists in the account. Paste its ID in **Tunnel ID**, or delete the old tunnel.                                                                               |
| Status stays **Waiting for connector** or **Down**                                             | Click **Recreate connector** and check the logs of `cloudflared-portainer` (`Registered tunnel connection`). The host needs outbound access to port 7844.                                        |
| `502 Bad Gateway` on the hostname                                                              | The connector cannot reach the destination: check the port (the one inside the container, not the published one) and the network.                                                                |
