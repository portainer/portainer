# Stack secrets API examples

Use an authenticated account over HTTPS. The paths below include the `/api` prefix. Send `Authorization: Bearer <JWT>` or `X-API-Key: <API key>` and use `Content-Type: application/json` for request bodies, including DELETE. Keep request bodies and credentials out of logs. All example IDs, revisions and values are illustrative.

The [Swagger](../docs/swagger.yaml) and [OpenAPI](../docs/openapi.yaml) specifications describe the request and response schemas. The browser [SDK](../../app/react/portainer/generated-api/portainer/sdk.gen.ts) includes the eleven management operations.

Both inventories are filtered by [ownership](README.md#ownership). Only administrators can change providers and reassign existing resources. To share a managed provider, include `accessControl` inside `provider` when creating or updating it. Omitting the field on update preserves the policy. Local secrets take `accessControl` at the top level. Omitting it on creation defaults to administrators for an administrator and private ownership for a regular user.

## Read the two inventories

| Request | What to use from the response |
| --- | --- |
| `GET /api/stack-secrets/providers` | `enabled` indicates whether catalog changes are available. `configured` and `fileGrants` come from server configuration. `providers` and `grants` are managed in Portainer. |
| `GET /api/stack-secrets` | `providers` lists local store aliases. Each item in `secrets` contains `reference`, `version` and `updatedAt` in Unix seconds. |

**Provider metadata** includes the optional `basePath` for both configured and managed external providers. Authorized regular users can see the base path for a shared provider. Additional managed connection settings such as the server URL and client ID are visible only to administrators.

**Service access** in a stack uses the same provider inventory. Filter both `fileGrants` and `grants` by `endpointId` and `stackId`. Each entry contains the stored service and source, which can include patterns. Only entries in `grants` can be revoked through the API.

**Catalog revision** applies to all managed providers and grants. Read the current `revision` before each change, including the first one when it is zero. Successful writes return HTTP 204 with no body. A configured Portainer store supplies the catalog encryption key. See [server setup](README.md#built-in-portainer-provider) if `enabled` is false.

**Secret version** applies to a single local reference. Creating or rotating a value returns HTTP 200 and the new metadata. Removing a local secret returns HTTP 204. Neither inventory returns stored credentials or secret values.

## Manage a provider

Use `POST /api/stack-secrets/providers` with one of these bodies. Substitute the current revision and your own settings. The examples are independent.

### Portainer

```json
{
  "revision": 0,
  "provider": {
    "name": "team",
    "type": "portainer",
    "accessControl": { "ownership": "restricted", "authorizedTeams": [7] }
  }
}
```

This creates a namespace under the existing management key. Skip this step if you want to use an existing local provider.

### Vault KV v2

```json
{
  "revision": 0,
  "provider": {
    "name": "vault",
    "type": "vault",
    "url": "https://vault.example.org",
    "mount": "kv",
    "basePath": "/applications"
  },
  "credential": "<vault-token>"
}
```

The reference `secret://vault/backend/token` selects field `token` under `kv/data/applications/backend`.

### Infisical

```json
{
  "revision": 0,
  "provider": {
    "name": "inf",
    "type": "infisical",
    "url": "https://infisical.example.org",
    "projectId": "<project-id>",
    "environment": "prod",
    "clientId": "<machine-identity-client-id>",
    "basePath": "/applications"
  },
  "credential": "<client-secret>"
}
```

The reference `secret://inf/backend/token` selects the shared secret `token` in `/applications/backend`.

For either external provider, `provider.ca` accepts a PEM certificate bundle as a string. File paths such as `tokenFile`, `clientSecretFile` and `caFile` belong in server configuration only.

**Update** with `PUT /api/stack-secrets/providers`. Send the full definition with the original name and type, plus the current revision. Omitting `credential` retains it unless you change the URL, CA or client ID. For those changes, provide the credential again.

**Remove** with `DELETE /api/stack-secrets/providers` after removing its managed grants and local secrets. Removing an external provider leaves the external data intact.

```json
{
  "revision": 5,
  "provider": { "name": "team" }
}
```

## Manage local values

Use an unversioned reference for all writes. Values must contain 1 to 65536 UTF-8 bytes. JSON strings can contain escaped newlines.

**Create** with `POST /api/stack-secrets`.

```json
{
  "reference": "secret://local/apps/DB_PASSWORD",
  "value": "<initial-value>"
}
```

**Rotate** with `PUT /api/stack-secrets`. Use the version from the latest metadata response. An existing container reads the new value at its next unpinned startup.

```json
{
  "reference": "secret://local/apps/DB_PASSWORD",
  "version": 1,
  "value": "<replacement-value>"
}
```

**Change ownership** with `PUT /api/stack-secrets` as an administrator. This example keeps the current value and version. The user and team must also have access to the provider.

```json
{
  "reference": "secret://team/apps/DB_PASSWORD",
  "version": 2,
  "accessControl": {
    "ownership": "restricted",
    "authorizedUsers": [12],
    "authorizedTeams": [7]
  }
}
```

**Remove all versions** with `DELETE /api/stack-secrets`. Revoke grants separately. Recreating the same name continues its version sequence.

```json
{
  "reference": "secret://local/apps/DB_PASSWORD",
  "version": 2
}
```

## Test a read and manage access

**Read test** with `POST /api/stack-secrets/test`. HTTP 204 means Portainer could read the secret. No value is returned. This check is independent of service authorization.

```json
{ "source": "secret://local/apps/DB_PASSWORD" }
```

For an external provider, send a concrete reference relative to its [base path](README.md#base-paths-and-references). With the Infisical definition above, send `{"source":"secret://inf/backend/token"}` to test `token` in `/applications/backend`. The test requires no catalog revision.

**Grant** with `POST /api/stack-secrets/grants`. **Revoke** with `DELETE /api/stack-secrets/grants` using the same grant and the latest revision. Both operations return HTTP 204. Use the Compose service key under `services`. The service and source accept [grant patterns](README.md#grant-patterns). A reference with `?version=1` requires a grant pinned to that version.

```json
{
  "revision": 1,
  "grant": {
    "endpointId": 7,
    "stackId": 42,
    "service": "backend",
    "source": "secret://local/apps/DB_PASSWORD"
  }
}
```

For a **bulk revocation**, send a nonempty `grants` array instead of `grant` in the DELETE body. Use the exact managed entries from the inventory. A wildcard identifies the stored rule itself. The server checks every entry before applying the selection in a single revision. If any entry is missing, duplicated or unauthorized, all grants remain unchanged. POST accepts only a single `grant`.

```json
{
  "revision": 3,
  "grants": [
    { "endpointId": 7, "stackId": 42, "service": "web-*", "source": "secret://inf/apps/*" },
    { "endpointId": 7, "stackId": 42, "service": "worker", "source": "secret://inf/apps/API_KEY" }
  ]
}
```

See the [two-host example](guide.md#5-grant-each-service-access) to give a second environment access. UI and API grants authorize startup reads only. Offline snapshots require [explicit server configuration](README.md#storage-trust-and-rotation).

## Handle errors

| HTTP status | Action |
| --- | --- |
| 400 | Check the JSON fields, reference syntax, provider type and required settings. Verify the provider is managed in Portainer before attempting an update. |
| 401 or 403 | Check authentication, provider and secret ownership, and stack permissions. A read test can also return 403 when the provider denies access. |
| 404 on a read test | Check the path, key and version. |
| 409 | Reload the relevant inventory. Check for an existing entry or a concurrent change before retrying. |
| 422 on provider removal | Remove grants and local secrets belonging to the provider first. |
| 500 | Check Portainer storage and server logs without recording request bodies. |
| 502 on a read test | Check the external server, TLS settings, credentials and provider availability. |

## Internal container protocol

`POST /api/stack-secrets/resolve` is reserved for `portainer-secret-init` on Portainer's HTTPS listener. The helper sends a signed container credential as the raw `application/octet-stream` body. The server verifies the container and its grants. The response is a sensitive JSON array of base64-encoded values in binding order. Administrator credentials cannot replace the signed credential. This operation is excluded from the browser SDK.
