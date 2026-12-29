# Use a secret on two Docker hosts

This walkthrough uses one Portainer server and two Linux Docker Standalone environments. Each stack reads the same secret as a file at startup. The example uses a disposable value and an image that checks for a nonempty file without printing its contents.

The screenshots show sample data. Your environment IDs, stack IDs and provider names will differ.

## 1. Prepare Portainer

Follow the [server setup](README.md#configure-the-portainer-server) and [key instructions](README.md#built-in-portainer-provider). Use a build that includes `/portainer-secret-init`. The two target images must match the Portainer server's CPU architecture.

Mount the two different keys and this `providers.json` read-only under `/run/secrets` on Portainer. Start the server with `--secret-providers /run/secrets/providers.json`. Replace the URL with a DNS name that containers on **both** hosts can resolve and reach over HTTPS.

```json
{
  "resolverURL": "https://portainer.example.org:9443",
  "signingKeyFile": "/run/secrets/resolver.key",
  "providers": {
    "local": {
      "type": "portainer",
      "config": { "keyFile": "/run/secrets/stack-store.key" }
    }
  },
  "grants": []
}
```

For a private CA, add `"caFile": "/run/secrets/portainer-ca.pem"` at the top level and mount the public CA bundle. The certificate must cover the host in `resolverURL`. Inside a container, `localhost` points back to that container. Portainer also needs to reach each Docker engine to verify the running container.

## 2. Choose a provider

Sign in as a Portainer administrator. Open **Administration → Secrets → Providers**. Select a row using its checkbox to enable the available actions above the table. The `local` provider comes from the server configuration. You can use it immediately. Skip to step 3 for this example.

![Providers with Test and Grant access actions, plus a separate service access table](images/providers.png)

For another provider, choose **Add provider**, enter its name and select its type. The name becomes the first part of the reference after `secret://`.

| Type | Settings | Where to create the value |
| --- | --- | --- |
| Portainer | A unique name for the new namespace | **Secrets → Secrets** |
| HashiCorp Vault (KV v2) | HTTPS server URL, KV mount and Vault token | Vault, as a string field at the requested path |
| Infisical | HTTPS server URL, environment slug, project ID, client ID and client secret | Infisical, as a shared secret in the selected environment |

For either external provider you can also enter a base path and a public CA certificate in PEM format. Choose **Save provider**. When editing a connection, enter the credential again if you change the URL, CA or client ID. The **Secrets** list only shows values managed in Portainer.

For a separate team namespace, choose **Portainer**, set **Ownership** to **Restricted** and select at least one authorized user or team before saving. For Vault or Infisical, sharing the provider lets those users grant any reference readable by its connection to their stacks.

![Restricted ownership with authorized user and team selectors](images/provider-ownership.png)

## 3. Create and test the secret

Open **Administration → Secrets → Secrets** and choose **Add secret**. Select `local`, enter `apps/DB_PASSWORD` under **Path and key**, and enter a disposable single-line value. Keep **Administrators** selected for this walkthrough. Choose **Create secret**.

To share management with a team, follow the [ownership instructions](README.md#ownership) for both the provider and the secret. The container grants in step 5 are separate.

![Add secret form with the local provider, path and masked value field](images/add-secret.png)

The list shows the reference, version and update time. Select `secret://local/apps/DB_PASSWORD` and choose **Copy reference** above the table.

![Secrets table with the reference, copy button, version and rotation actions](images/secrets.png)

Go back to **Providers**, select `local`, choose **Test** and paste the full reference. Choose **Test connection**. A successful result confirms that Portainer can read the key. Service access and connectivity from each host are checked separately during deployment.

## 4. Create two Compose stacks

In each environment, open **Stacks → Add stack**. Create a test stack with the following Compose file. This first deployment gives each stack an ID before it requests any secrets.

```yaml
services:
  backend:
    image: alpine:3.21
    command: ["sleep", "86400"]
```

These example IDs illustrate the two independent access grants.

| Docker environment | Stack | Service | Exact reference |
| --- | --- | --- | --- |
| Host A (7) | demo-a (42) | backend | `secret://local/apps/DB_PASSWORD` |
| Host B (9) | demo-b (57) | backend | `secret://local/apps/DB_PASSWORD` |

## 5. Grant each service access

Under **Secrets → Providers**, select `local` and choose **Grant access** above the table.

1. Select the Compose stack on host A. Check the environment and stack IDs in the selection.
2. Enter `backend` as the service name and `secret://local/apps/DB_PASSWORD` as the reference.
3. Choose **Grant access** and verify the row under **Service access**.
4. Repeat for host B. A grant on host A gives no access on host B.

Only grant access to trusted services. Anyone who can replace the service command or image can extract its secrets.

<details>
<summary>Equivalent configuration for file-managed grants</summary>

As an alternative to the UI, replace the empty `grants` array in step 1 with the following entries using your actual IDs. Restart Portainer after editing the file. The resulting grants appear as read-only in **Service access**.

```json
[
  {
    "endpointId": 7,
    "stackId": 42,
    "service": "backend",
    "sources": ["secret://local/apps/DB_PASSWORD"]
  },
  {
    "endpointId": 9,
    "stackId": 57,
    "service": "backend",
    "sources": ["secret://local/apps/DB_PASSWORD"]
  }
]
```

</details>

## 6. Deploy and verify on both hosts

Replace the initial Compose file in each test stack with the following version and update the stack through Portainer. Use the original YAML. The output of `docker compose config --format json` can omit `x-portainer-secrets`, leaving Portainer without the binding.

```yaml
services:
  backend:
    image: alpine:3.21
    command: ["/bin/sh", "-ec", "test -s /run/secrets/db_password && echo 'Secret file ready' && exec sleep 86400"]
    x-portainer-secrets:
      - source: secret://local/apps/DB_PASSWORD
        type: file
        target: /run/secrets/db_password
```

Check each container's logs for `Secret file ready`. This marker verifies that the application can read a nonempty file. Avoid printing the file or dumping the process environment.

For applications that require an environment variable, use the [environment shorthand](README.md#declare-bindings-in-compose) and adapt the application command accordingly.

## 7. Rotate or revoke

- Select the secret in **Secrets → Secrets** and choose **Rotate**. Verify that the displayed version increases. Restart each container separately. Unpinned references read the latest value on the next start. Until both have restarted, the two hosts may be using different versions.
- **Pin** a version by adding `?version=1` to the reference in both the grant and Compose. An unversioned grant does not authorize a pinned reference.
- Select the grant for host B under **Service access** and choose **Revoke**. Future startup reads on B fail while A keeps its own grant. A running application retains the value it already received. Restore the grant before restarting B if it must remain available.
- **Clean up** the disposable example by removing both test stacks, revoking their grants and removing the test secret. Removing a local secret deletes all its versions.

## Troubleshooting

| Symptom | Check |
| --- | --- |
| **Add provider** is missing | Check the server flag and the initial Portainer store. With multiple file-configured stores, name the management store `local`. |
| **Test** succeeds but a deployment is denied | Compare the exact reference, service name and both IDs. Check that Portainer can inspect the running container on that environment. |
| Only one host fails to start | Check container DNS, HTTPS routing, the resolver certificate and the grant on that host. |
| A rotated value appears unchanged | Check for a pin, a still-running process or [deployment snapshots](README.md#storage-trust-and-rotation). |
| A provider cannot be removed | Revoke its managed grants and remove its local secrets first. File-based definitions must be changed on the server. |

See [deployment feedback](README.md#deployment-feedback) for the difference between an error during Portainer deployment and a later independent Docker restart.
