# Contributing Guidelines

Some basic conventions for contributing to this project.

## General

Please make sure that there aren't existing pull requests attempting to address the issue mentioned. Likewise, please check for issues related to update, as someone else may be working on the issue in a branch or fork.

- Please open a discussion in a new issue / existing issue to talk about the changes you'd like to bring
- Develop in a topic branch based on the default branch, and open your pull request against it

When creating a new branch, prefix it with the _type_ of the change (see **Commit Message Format** below), followed by a slash and a short kebab-case description:

```
<type>/<short-desc>
```

For example, a bugfix for the templates view could be `fix/template-selection`. If you are working from an existing issue, include its number: `fix/361-template-selection`.

## Issues open to contribution

Want to contribute but don't know where to start? Have a look at the issues labeled with the `good first issue` label: https://github.com/portainer/portainer/issues?q=is%3Aopen+is%3Aissue+label%3A%22good+first+issue%22

## Commit Message Format

Each commit message should include a **type**, a **scope** and a **subject**:

```
 <type>(<scope>): <subject>
```

Lines should not exceed 72 characters. This allows the message to be easier to read on GitHub as well as in various git tools and produces a nice, neat commit log ie:

```
 #271 feat(containers): add exposed ports in the containers view
 #270 fix(templates): fix a display issue in the templates view
 #269 style(dashboard): update dashboard with new layout
```

### Type

Should be one of the following:

- **feat**: A new feature
- **fix**: A bug fix
- **docs**: Documentation only changes
- **style**: Changes that do not affect the meaning of the code (white-space, formatting, missing
  semi-colons, etc)
- **refactor**: A code change that neither fixes a bug or adds a feature
- **test**: Adding missing tests
- **chore**: Changes to the build process or auxiliary tools and libraries such as documentation
  generation

### Scope

The scope could be anything specifying place of the commit change. For example `networks`,
`containers`, `images` etc...
You can use the **area** label tag associated on the issue here (for `area/containers` use `containers` as a scope...)

Prefer a single canonical scope per domain to avoid drift, e.g. `kubernetes` (not `k8s`/`kube`), `stacks` (not `stack`), `edgestacks` (not `edgestack`/`edge/stacks`).

### Subject

The subject contains succinct description of the change:

- use the imperative, present tense: "change" not "changed" nor "changes"
- don't capitalize first letter
- no dot (.) at the end

## Contribution process

For security issues please refer to our [Security](SECURITY.md) policy.

Bug reports and feature requests should start with a GitHub issue. PRs are welcome, but not all feature requests are accepted, so it pays to raise the issue first. We don't guarantee a response on every issue — if you'd rather not wait, open the PR and make the case in the description.

## Build and run Portainer locally

Ensure you have Docker, Node.js, pnpm, and Golang installed in the correct versions.

Install dependencies:

```sh
$ make deps
```

Then build and run the project in a Docker container:

```sh
$ make dev
```

Portainer server can now be accessed at <https://localhost:9443>. and UI dev server runs on <http://localhost:8999>.

if you want to build the project you can run:

```sh
make build-all
```

For additional make commands, run `make help`.

Find more detailed steps at <https://docs.portainer.io/contribute/build>.

### Build customization

You can customize the following settings:

- `PORTAINER_DATA`: The host dir or volume name used by portainer (default is `/tmp/portainer`, which won't persist over reboots).
- `PORTAINER_PROJECT`: The root dir of the repository - `${portainerRoot}/dist/` is imported into the container to get the build artifacts and external tools (defaults to `your current dir`).
- `PORTAINER_FLAGS`: a list of flags to be used on the portainer commandline, in the form `--admin-password=<pwd hash> --feat hsts` (default: `""`).

## Testing your build

The `--log-level=DEBUG` flag can be passed to the Portainer container in order to provide additional debug output which may be useful when troubleshooting your builds. Please note that this flag was originally intended for internal use and as such the format, functionality and output may change between releases without warning.

## Adding api docs

When adding a new resource (or a route handler), we should add a new tag to api/http/handler/handler.go#L136 like this:

```
// @tag.name <Name of resource>
// @tag.description a short description
```

When adding a new route to an existing handler use the following as a template (you can use `swapi` snippet if you're using vscode):

```
// @id
// @summary
// @description
// @description **Access policy**:
// @tags
// @security ApiKeyAuth
// @security jwt
// @accept json
// @produce json
// @param id path int true "identifier"
// @param body body Object true "details"
// @success 200 {object} portainer. "Success"
// @success 204 "Success"
// @failure 400 "Invalid request"
// @failure 403 "Permission denied"
// @failure 404 " not found"
// @failure 500 "Server error"
// @router /{id} [get]
```

explanation about each line can be found [here](https://github.com/swaggo/swag#api-operation)

After changing these annotations, regenerate the TypeScript API client and types — see [Generating API types](#generating-api-types) below.

## Generating API types

The frontend consumes a TypeScript API client (SDK functions and request/response types) generated from the Go API's Swagger annotations. Regenerate it after any API change — a new endpoint, a changed request/response shape, or a removed endpoint:

```sh
make generate-api
```

> **Always use `make generate-api`, not the bare `pnpm generate-api`.** The pnpm script runs `openapi-ts` _only_ — it reads the existing `api/docs/openapi.yaml` and never rebuilds it from the Go backend. If that spec is stale (for example, you pulled a branch that added an endpoint but didn't rebuild the docs), the generator silently drops the missing symbols, leaving the frontend referencing SDK functions and types that no longer exist (`export 'X' was not found in '@api/sdk.gen'`). `make generate-api` rebuilds the spec from current Go code first, so it can't go stale.

### Pipeline

```
Go Swagger annotations
  → api/docs/swagger.yaml        (make docs-build, via swaggo/swag)
  → api/docs/openapi.yaml        (swagger2openapi + validation)
  → app/react/portainer/generated-api/portainer/   (hey-api/openapi-ts)
```

### Output

Generated files live in `app/react/portainer/generated-api/portainer/`. Do **not** edit them by hand — your changes will be overwritten on the next run. Import from the generated client instead of writing direct axios calls:

- `@api/sdk.gen` — SDK functions
- `@api/types.gen` — request/response types

### Configuration

`openapi-ts.config.ts` controls the generator (output path, plugins, and tag filters). Deprecated operations and the machine-only `edge_agent` and `stack_secret_init` routes are excluded from the browser SDK. The [Compose stack secrets management operations](api/stacksecrets/api.md) use the `stack_secrets` tag and are included. Access depends on the operation, resource ownership and stack permissions.

## Licensing

See the [LICENSE](https://github.com/portainer/portainer/blob/HEAD/LICENSE) file for our project's licensing. We will ask you to confirm the licensing of your contribution.

We may ask you to sign a [Contributor License Agreement (CLA)](http://en.wikipedia.org/wiki/Contributor_License_Agreement) for larger changes.
