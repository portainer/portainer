# LibStack

LibStack is a library that provides an abstraction to run stacks. Currently it supports Docker Compose, but we plan to support other formats in the future.

## Linux Compose stack secrets

Portainer supplies a resolver to the Compose deployer and passes the environment and stack IDs in `DeployOptions`. Each service can declare `x-portainer-secrets`. Use `x-portainer-secret-options` on the project or service to control resolution. For example, an application that reads a password file can use the following service definition.

```yaml
services:
  backend:
    image: mycompany/backend
    environment:
      DB_PASSWORD_FILE: /run/secrets/db_password
    x-portainer-secrets:
      - source: secret://local/apps/DB_PASSWORD
        type: file
        target: /run/secrets/db_password
```

Portainer checks each concrete reference against grants for the environment, stack and Compose service key. Grants may use [service and path patterns](../../api/stacksecrets/README.md#grant-patterns). For external providers, use a path relative to the configured [base path](../../api/stacksecrets/README.md#base-paths-and-references).

The Compose integration installs the Linux helper in a per-container volume. In the default `startup` mode, the helper requests values over HTTPS each time the entrypoint runs. A failed lookup prevents the application from starting. The optional `deployment` mode needs an explicit file-based grant and keeps an unencrypted snapshot in the volume.

- [Server setup, options and limitations](../../api/stacksecrets/README.md)
- [Provider setup and a two-host example](../../api/stacksecrets/guide.md)
- [Shared binding parser and protocol](../stacksecrets/spec.go)
- [Compose integration](compose/secrets.go) and [startup feedback](compose/secret_status.go)

Run `go test ./pkg/stacksecrets` and `go test ./pkg/libstack/compose -run TestSecretExtensions` from the repository root. See the [integration test instructions](../../api/stacksecrets/README.md#development) for the Docker restart test.
