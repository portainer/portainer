# Stack secrets for Linux Docker Compose

Portainer can start an existing Linux image with environment variables or files resolved from its built-in store, Infisical or Vault KV v2. Stack files contain only references. The default `startup` mode fetches the current values every time Docker runs the container entrypoint, including after `docker restart` or a host reboot.

Start with the [illustrated two-host walkthrough](guide.md) for a working example. For automation, see the [management API examples](api.md), [Swagger specification](../docs/swagger.yaml) and [OpenAPI specification](../docs/openapi.yaml).

## Configure the Portainer server

1. Build the Linux image with `make build-image`. The build includes the static `/portainer-secret-init` binary. The target image and Portainer must use the same CPU architecture.
2. Use an existing Compose stack or deploy the service without secret bindings first to obtain a stack ID. Identify the Portainer environment ID and the Compose service name. Grant access only to trusted stacks, images, Git sources and editors. Anyone who controls a service can read its secrets.
3. Create a dedicated random signing key, for example with `openssl rand -out resolver.key 32`. Keep it stable across Portainer restarts. Portainer uses this key to sign individual container credentials. Only the server needs the key and provider credentials.
4. Mount the JSON file and the credentials below read-only into Portainer. Start Portainer with `--secret-providers /run/secrets/providers.json`. Omitting the flag disables the feature. Restart Portainer after changing file-based definitions or grants. External provider credential files are read at request time. Changes made in the UI take effect immediately.
5. Set `resolverURL` to an HTTPS address reachable from the containers. The resolver accepts POST requests at `/api/stack-secrets/resolve` on Portainer's HTTPS listener. Configure a reverse proxy to forward the path over HTTPS. Keep request and response bodies out of logs. For private PKI or images without a trust store, set the top-level `caFile` to a PEM bundle that verifies the resolver certificate. Portainer copies this public bundle to each container. Each external provider can also specify its own `caFile` in `config`.

If Portainer runs in Compose, add the following settings to the **Portainer server** service. Merge them with its existing command arguments and mounts. The directory in this example contains `providers.json` and the key files referenced below. Keep the provider configuration and keys on the server. Agents do not need the flag.

```yaml
services:
  portainer:
    image: portainer-with-secret-init:local
    command: ["--secret-providers", "/run/secrets/providers.json"]
    volumes:
      - ./portainer-secrets:/run/secrets:ro
```

Replace the example image with your build from step 1. Keep the existing Portainer data volume, ports and environment connection settings.

## Built-in Portainer provider

Generate a separate encryption key with `openssl rand -out stack-store.key 32`. Mount the raw 32-byte file read-only into Portainer, outside its data directory. Keep a separate backup of this key. Portainer reads it on startup. Replacing or losing it makes existing values unreadable and prevents the provider from loading. Rotating a secret value does not change this key.

This example needs no external provider. Adjust the URL and scope to your installation.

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
  "grants": [{
    "endpointId": 7,
    "stackId": 42,
    "service": "backend",
    "sources": ["secret://local/apps/DB_PASSWORD"]
  }]
}
```

In **Administration → Secrets → Secrets**, choose **Add secret**, select `local`, enter `apps/DB_PASSWORD` and save the value. Use the copy icon beside the reference. Paste the reference into the service definition.

```yaml
services:
  backend:
    image: mycompany/backend
    x-portainer-secrets:
      DB_PASSWORD: secret://local/apps/DB_PASSWORD
```

**Rotate** adds a version. Running applications retain their current values until restarted. Old versions remain encrypted in the database for pinned references. **Remove** deletes all versions from the live store. Recreating the name continues the version counter so old pins stay invalid. Unversioned grants still apply to the recreated name. Revoke those grants if the name changes purpose.

Portainer encrypts values with AES-256-GCM and binds each ciphertext to its reference and version. Names, version numbers and timestamps remain visible in the database and backups. Keep secret material out of names. Existing backups and deployment snapshots have their own retention lifetimes.

### Manage providers and access in Portainer

Open **Administration → Secrets → Providers**. The server configuration supplies the initial Portainer store and its key. If several Portainer stores are configured, name the one used for management `local`. With a single store, its alias can be any valid provider name. Keep the same key across restarts. Portainer encrypts the managed provider settings, credentials and grants in the database with this key.

- Use **Add provider** to add a Portainer namespace, a Vault KV v2 mount or an Infisical project and environment. Portainer namespaces share the configured key and have separate secret references. Manage external secret values in their source system.
- The **Base path** column shows each provider's configured path or a dash if it has none. Use **Quick Actions** to edit, test or grant access directly from a row. Only available actions appear. You can also select a provider and use the toolbar.
- Choose **Test**. Enter the relative path and secret name beside the fixed prefix. The result appears briefly in the upper-right corner. A failed test leaves the input available for correction. The test checks read access without returning the value to the browser. See the [illustrated base path example](guide.md#how-an-external-base-path-works).
- When editing an external connection, re-enter the credential if the URL, CA or client ID changes. A change to the base path redirects reads for existing references, so review the affected grants before saving.
- Select a provider and choose **Grant access**. Select an existing Compose stack and enter the Compose service name and secret reference or patterns. Repeat for other stacks or environments. Under **Service access**, select one or more managed grants and choose **Revoke**. The change applies to the whole selection in one revision. Running applications retain previously received values. UI grants allow startup reads only.
- Open the details of a Portainer-managed Compose stack to review the rules visible to you under **Service access to secrets**. The copy icon copies the reference or pattern. The table shows configured grants, including rules for services awaiting deployment. A listed rule does not indicate that a container has read a secret.
- To manage all grants in Portainer, start with `"grants": []` in the server configuration. File-based definitions and grants are read-only in the UI. Remove managed grants and local secrets before deleting a managed provider.

### Grant patterns

Use `*` in a service name or in an individual path segment of a secret reference. Matching is case-sensitive. Each grant belongs to one environment, stack and provider. Use the service key under `services` in Compose. For example, `web-*` covers `web-prod` and `web-test`. Use `web` for the service named exactly `web`. A single `*` as the service covers every service in the stack.

| Grant pattern | Matches | Excludes |
| --- | --- | --- |
| `secret://production/apps/*` | `secret://production/apps/DB_PASSWORD` | `secret://production/apps/db/PASSWORD` |
| `secret://production/apps/*/token` | `secret://production/apps/backend/token` | `secret://production/apps/token` |
| `secret://production/apps/DB_*?version=1` | `secret://production/apps/DB_PASSWORD?version=1` | `secret://production/apps/DB_PASSWORD` |

Use an explicit segment for each directory level. Recursive `**`, provider wildcards and version wildcards are unsupported. A pinned version requires a matching version in the grant.

Patterns work in the UI, API and server configuration. Compose bindings and provider tests always use concrete references. Anyone controlling a matching service can request **any** key covered by its grants. Prefer exact references for sensitive keys. Overlapping grants are additive, so revoking one rule leaves other matching rules in effect. Only administrators can grant path patterns for local stores because local keys have individual owners.

### Ownership

The **Ownership** column shows who can use a provider or manage a local secret. Existing records and file definitions without an access policy default to **Administrators**. Administrators always retain access.

| Mode | Who has access |
| --- | --- |
| Administrators | Portainer administrators only |
| Private | The individual owner and administrators |
| Restricted | Selected users, members of the selected teams and administrators |
| Public | All signed-in users, subject to provider access |

1. As an administrator, choose **Add provider** or select a managed provider and choose **Edit**. Select **Restricted**, then choose the users or teams. For a file-managed provider, place `"accessControl": {"ownership":"restricted","authorizedTeams":[7]}` alongside `type` and `config` in its definition and restart Portainer. Use your actual team ID.
2. Under **Secrets → Secrets**, create a secret in that provider. Regular users can create private secrets or restrict them to their own teams. Administrators can select **Change ownership** above the table to reassign an existing secret without entering a value or creating a version.
3. Members need **both** provider and local secret access to list, test, rotate, remove or grant an existing secret. Changing provider settings, removing a provider and changing an existing ownership policy require administrator access.

**External providers** delegate all references readable by their configured connection. Use a dedicated, narrowly scoped Vault or Infisical identity before sharing a provider. Users with access can make those values available to workloads they manage.

**Service access** is independent of ownership. Regular users must also have access to the target Docker environment, permission to manage stacks and access to that Compose stack. Changing ownership does not revoke existing container grants. Review and revoke those grants separately. Only administrators can recreate a deleted name while a grant for that path remains.

### Management API

Use authenticated HTTPS requests to `/api/stack-secrets`. Management responses contain metadata only. Write requests use JSON. Values must contain 1 to 65536 UTF-8 bytes. Use the API for multiline values.

| Method | Request |
| --- | --- |
| GET | List configured Portainer provider aliases and current secret metadata |
| POST | Create with `reference` and `value` |
| PUT | Rotate with `reference`, current `version` and new `value`. Administrators can send `accessControl` in place of the value to change ownership |
| DELETE | Remove all versions with `reference` and current `version` |

Use unversioned references for management. A duplicate create or stale version returns HTTP 409. Refresh the list before retrying.

Use [the provider and grant API](api.md) for catalog changes, read tests and revocation. Catalog operations use a shared `revision`. Each local secret has its own `version`.

## External providers

Example `providers.json` for environment 7, stack 42 and service `backend`. Remove unused providers and grants.

This example uses file-based configuration only. To manage additional providers through the UI, also include the [built-in store](#built-in-portainer-provider) and its key. Each Docker host can use the same provider aliases through one Portainer server. Grant each stack and service access separately.

```json
{
  "resolverURL": "https://portainer.example.org:9443",
  "signingKeyFile": "/run/secrets/resolver.key",
  "caFile": "/run/secrets/portainer-ca.pem",
  "providers": {
    "production": {
      "type": "infisical",
      "config": {
        "url": "https://infisical.example.org",
        "projectId": "replace-with-project-id",
        "environment": "prod",
        "basePath": "/applications",
        "clientId": "replace-with-machine-identity-client-id",
        "clientSecretFile": "/run/secrets/infisical-client-secret"
      }
    },
    "internal": {
      "type": "vault",
      "config": {
        "url": "https://vault.example.org",
        "mount": "kv",
        "basePath": "/applications",
        "tokenFile": "/run/secrets/vault-token"
      }
    }
  },
  "grants": [
    {
      "endpointId": 7,
      "stackId": 42,
      "service": "backend",
      "sources": [
        "secret://production/database/password",
        "secret://internal/backend/token"
      ]
    }
  ]
}
```

Infisical uses [Universal Auth](https://infisical.com/docs/documentation/platform/identities/universal-auth) and the [v4 secret API](https://infisical.com/docs/api-reference/endpoints/secrets/read). The example reads the shared secret `password` in `/applications/database`, with imports and nested references disabled. Vault uses a token file and [KV v2](https://developer.hashicorp.com/vault/api-docs/secret/kv/kv-v2). The example selects field `token` from `kv/data/applications/backend`. Restrict provider identities to the paths they need.

### Base paths and references

The provider prepends its base path when reading a secret. For the Infisical example above, the key `password` lives under `/applications/database`.

| Where | Value |
| --- | --- |
| Provider **Base path** | `/applications` |
| **Test** fixed prefix | `secret://production/applications/` |
| **Test** editable field | `database/password` |
| Grant, API test source and Compose source | `secret://production/database/password` |

The provider alias, path and key are case-sensitive. If you include the base path in the source, the provider prepends it again.

## Declare bindings in Compose

Put `x-portainer-secrets` under each service that needs secrets. Set `x-portainer-secret-options` alongside `services` for project defaults. A service with bindings can override individual options. The example below shows the default options and uses the two external aliases and grants above.

Each service accepts 1 to 64 bindings with distinct targets and a combined value size of at most 1 MiB. Always use concrete sources. Wildcards belong in grants only.

```yaml
x-portainer-secret-options:
  resolve: startup
  timeout: 30s
  retries: 5
  onFailure: abort

services:
  backend:
    image: mycompany/backend
    environment:
      DB_PASSWORD_FILE: /run/secrets/db_password
    x-portainer-secrets:
      - source: secret://production/database/password
        target: /run/secrets/db_password
        type: file
      - source: secret://internal/backend/token
        target: API_TOKEN
        type: environment
```

- `type: file` creates the file at the target path. The application must read it. Use `DB_PASSWORD_FILE` only if the application supports that setting. File bindings require exclusive use of `/run/secrets`.
- `type: environment` supplies the value directly to the application as `API_TOKEN`. Remove duplicate targets from both `environment` and any `env_file` loaded by the service.

For environment variables alone use the shorthand inside a service.

```yaml
x-portainer-secrets:
  DB_PASSWORD: secret://production/database/password
  API_TOKEN: secret://internal/backend/token
```

The provider name is a local alias. A pinned version such as `secret://production/database/password?version=3` needs a grant pinned to version 3. The optional version defaults to the current value. Repeated references within a single resolution share one result. A service may override the top-level options. The total timeout ranges from 1 second to 2 minutes and includes up to 10 retries with backoff. Each server request is capped at 30 seconds. Only `abort` is supported. If any binding fails, init exits with status 1 before launching the application. Docker restart policies still apply.

## Deployment feedback

When Compose starts a container with secret bindings, Portainer waits for the init process to confirm that it has prepared all bindings and located the application entrypoint. It checks a small result file in the init volume. Each start gets a new attempt ID so a previous success cannot hide a failure. The wait allows the configured timeout plus five seconds for Docker and the status check.

On failure, open the stack's **Deployment error** section. For example, `service backend: secret not found. Check the provider path, key and version` indicates a failed lookup. An access error points to the service grant or provider credentials. Only predefined messages reach the deployment history. Provider response bodies, secret references and container logs stay out of the report.

This check covers secret initialization during a Portainer Compose deployment. Application readiness still depends on the application's own health check. Independent Docker restarts run init again and log failures to stderr without changing the last Portainer deployment result.

## Storage, trust and rotation

- **Startup** keeps a signed bearer credential and init binary in a dedicated anonymous Docker volume mounted at `/.portainer-init`. Each replica gets a credential for its own Docker ID and exact sources. Portainer verifies the signature, grants, stack, environment, service and running container on every request. Protect the volume like a credential. Anyone who copies it can request those sources while that container is running. Revoking the last matching managed grant blocks future reads immediately. For file-based grants, restart Portainer after editing the configuration. Recreate containers after rotating the signing key or changing the resolver URL or CA.
- **Deployment** requires `"allowDeployment": true` on the corresponding grant and `resolve: deployment` in Compose. Portainer resolves values before Compose updates services. Each deployment recreates affected containers. Restarts reuse a **recoverable, unencrypted copy** in the init volume even when Portainer or the provider is offline. Revocation does not erase existing copies. For deployment-only installations the resolver URL, CA and signing key may be omitted.
- Portainer attempts to remove its marked anonymous volume on replacement and stack removal. Manual removal outside Portainer, disabled provider support, old Docker engines or interrupted operations may leave volumes behind. Restrict Docker and volume access, including backups. Check for orphans with `docker volume ls --filter label=io.portainer.secret-init=true --filter dangling=true`.
- The helper runs as the configured container user and replaces itself with the original command. Files use mode `0400` on a new tmpfs at `/run/secrets`. File targets must be direct children of that directory. Applications that change UID must handle file ownership. Conflicting mounts and `volumes_from` are unsupported. Environment values reach the application process and its children. Docker's configured environment, Compose interpolation, builds, health checks and separate `docker exec` processes do not receive those injected variables.
- Use this feature with Portainer's standard Compose deployment path. Swarm, Kubernetes, Edge stacks and the relative-path unpacker have no startup integration. Other Compose clients may silently ignore extension fields. Use an application that fails safely when required secrets are absent.

## Development

For a file-configured provider, add a factory to [providers.go](providers.go) and implement `Provider.GetSecret`. For a managed provider, also update the definition, validation and construction in [catalog.go](catalog.go) and the [provider form](../../app/react/portainer/stack-secrets/ProviderForm.tsx). The resolver owns grants and the container protocol. Keep credentials out of definitions returned by the API.

The [management API annotations](../http/handler/stacksecrets/swagger.go) describe the methods dispatched by the shared HTTP handler. The container-only operation is documented on `Resolver.ServeHTTP`. Run `make generate-api` after API changes, then check the [generated client](../../app/react/portainer/generated-api/portainer/sdk.gen.ts). See [Generating API types](../../CONTRIBUTING.md#generating-api-types).

Run `go test ./api/stacksecrets ./api/dataservices/stacksecret ./api/http/handler/stacksecrets ./pkg/stacksecrets` and `go test ./pkg/libstack/compose -run TestSecretExtensions`. The opt-in `TestSecretDockerRestart` compares a file from the built-in provider with an environment variable from a simulated Vault server. It uses Docker Desktop, a local `nginx:alpine` image and temporary TLS endpoints. Set `TEST_SECRET_INIT` to the absolute path of the Linux helper and run `go test ./pkg/libstack/compose -run TestSecretDockerRestart -count=1`.
