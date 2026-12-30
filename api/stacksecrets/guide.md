# Use a secret on two Docker hosts

This walkthrough uses one Portainer server and two Linux Docker Standalone environments. Each stack reads the same secret as a file at startup. The example uses a disposable value and an image that checks for a nonempty file without printing its contents.

The screenshots show the example after setup, including two optional external providers. You only need the `local` provider for this walkthrough. Substitute your own environment and stack IDs.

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

Sign in as a Portainer administrator. Open **Administration → Secrets → Providers**. Find `local` and check that **Managed by** says **Server configuration**. A dash in **Base path** means there is no prefix to add.

Use **Quick Actions** in the provider row or select its checkbox to enable the toolbar. The pencil opens **Edit**, the plug opens **Test** and the shield opens **Grant access**. The pencil is available to administrators for providers managed in Portainer. Edit file-configured providers on the server.

![Provider base paths and quick actions above the two service grants for the example stacks](images/providers.png)

For the local store, [continue to step 3](#3-create-and-test-the-secret).

### Optional providers

For another provider, choose **Add provider**, enter its name and select its type. The name becomes the first part of the reference after `secret://`.

| Type | Settings | Where to create the value |
| --- | --- | --- |
| Portainer | A unique name for the new namespace | **Secrets → Secrets** |
| HashiCorp Vault (KV v2) | HTTPS server URL, KV mount and Vault token | Vault, as a string field at the requested path |
| Infisical | HTTPS server URL, environment slug, project ID, client ID and client secret | Infisical, as a shared secret in the selected environment |

For either external provider you can also enter a base path and a public CA certificate in PEM format. Choose **Save provider**. When editing a connection, enter the credential again if you change the URL, CA or client ID. The **Secrets** list shows metadata for local secrets only.

For a separate team namespace, choose **Portainer**, set **Ownership** to **Restricted** and select at least one authorized user or team before saving. For Vault or Infisical, sharing the provider lets those users grant any reference readable by its connection to their stacks.

![Vault provider with the base path /applications and restricted access for the Platform team](images/provider-ownership.png)

## 3. Create and test the secret

Open **Administration → Secrets → Secrets** and choose **Add secret**. Select `local`, enter `apps/DB_PASSWORD` under **Path and key**, and enter a disposable single-line value. Keep **Administrators** selected for this walkthrough. Choose **Create secret**.

To share management with a team, follow the [ownership instructions](README.md#ownership) for both the provider and the secret. The container grants in step 5 are separate.

![Add secret form with the local provider, path and masked value field](images/add-secret.png)

The list shows the reference, ownership, version and update time. Use the copy icon beside `secret://local/apps/DB_PASSWORD` to copy the reference for step 5. The value stays hidden.

![Secrets table with the reference, copy button, version and rotation actions](images/secrets.png)

Go back to **Providers** and choose **Test** on the `local` row. Enter `apps/DB_PASSWORD` beside the fixed `secret://local/` prefix and choose **Test connection**. The result appears briefly in the upper-right corner. On failure, correct the path in the open form and retry.

![Provider test successful notification confirming that the local secret is readable](images/test-success.png)

This test checks whether Portainer can read the key. Deployment checks service access and connectivity from each host separately.

### How an external base path works

Suppose the Infisical provider `production` has base path `/applications`. To test the key `password` in `/applications/database`, enter only `database/password`. Portainer displays the base path in the fixed prefix and adds it once when reading the secret.

![Fixed prefix secret://production/applications/ with database/password in the editable field](images/provider-test.png)

Use `secret://production/database/password` in grants, API requests and Compose. Including `applications` there would make Portainer look under `/applications/applications/database`.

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

Under **Secrets → Providers**, choose **Grant access** on the `local` row.

1. Select the Compose stack on host A. Check the environment and stack IDs in the selection.
2. Enter the Compose service key `backend` under **Service name**. Replace the entire **Secret reference** field with the reference copied in step 3, or append `apps/DB_PASSWORD` to the prefilled `secret://local/`.
3. Choose **Grant access** and verify the row under **Service access**.
4. Repeat for host B. A grant on host A gives no access on host B.

![Grant form for backend in demo-a on environment 7, stack 42](images/grant-access.png)

Open each stack's details and check **Service access to secrets**. This read-only table shows the rules you can see for that environment and stack, even before a service uses them. The copy icon copies the reference or pattern. Manage the grants under **Providers → Service access**.

For this example, keep the exact service and reference. A [pattern](README.md#grant-patterns) such as `web-*` with `secret://local/apps/*` lets every matching service read every current and future key directly under `apps`. Anyone who can replace the service command or image can extract those secrets.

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
- **Clean up** by selecting both remaining grants in **Service access** and confirming **Revoke (2)**. If you already revoked one grant, select only the remaining one. Remove the test stacks and then the test secret. Removing a local secret deletes all its versions.

![Two managed grants selected for revocation in Service access](images/revoke.png)

Portainer revokes the selection in one operation. Grants marked **Server configuration** are read-only here. To revoke those, update the file and restart Portainer. Check for overlapping patterns if access continues after revocation.

## Troubleshooting

| Symptom | Check |
| --- | --- |
| **Add provider** is missing | Check the server flag and the initial Portainer store. With multiple file-configured stores, name the management store `local`. |
| **Test** succeeds but a deployment is denied | Check both IDs, the Compose service key under `services`, the provider alias, relative path and version against the grants. The service key can differ from `container_name` and the stack name. |
| A provider reports a missing secret | Check the selected environment, path and key. Omit the configured base path from the editable field and the source reference. |
| Only one host fails to start | Check container DNS, HTTPS routing, the resolver certificate and the grant on that host. |
| A rotated value appears unchanged | Check for a pin, a still-running process or [deployment snapshots](README.md#storage-trust-and-rotation). |
| A provider cannot be removed | Revoke its managed grants and remove its local secrets first. File-based definitions must be changed on the server. |

See [deployment feedback](README.md#deployment-feedback) for the difference between an error during Portainer deployment and a later independent Docker restart.
