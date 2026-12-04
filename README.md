# GitHub CLI MCP

A small MCP server backed by the official [GitHub CLI](https://cli.github.com/). It complements the official GitHub MCP with Release writes and provides typed Actions tools. It does not expose an arbitrary shell, raw `gh` commands, or the host filesystem.

## Tools

| Group | Tools |
| --- | --- |
| Releases | `github_release_list`, `github_release_get`, `github_release_latest`, `github_release_create`, `github_release_edit`, `github_release_delete` |
| Release assets | `github_release_asset_upload`, `github_release_asset_delete` |
| Actions | `github_workflow_list`, `github_workflow_dispatch`, `github_run_list`, `github_run_get`, `github_run_rerun`, `github_run_cancel` |

Release delete leaves the Git tag in place. Upload accepts up to 2 MiB of base64-decoded data with a plain filename, not a path. Use the CLI directly for large artifacts. With overwrite enabled, GitHub CLI removes the old asset before uploading; a failed upload can leave it missing. Actions tools dispatch workflows already configured in the repository; this bridge does not create or edit workflow files.

## Use it

**Stdio (default):**

```sh
export GH_TOKEN               # load your own token securely before running
docker run --rm -i -e GH_TOKEN ghcr.io/tellok/github-cli-mcp:latest
```

For Docker MCP Gateway, import [the catalog example](catalog/github-cli.yaml), bind `github-cli.GH_TOKEN` in its secret store, and enable `github-cli`. Expose only the required tools via your Gateway profile. In production, pin an image tag or digest when reproducibility matters.

**Streamable HTTP:**

```sh
export GH_TOKEN GITHUB_MCP_HTTP_TOKEN
docker run --rm -p 127.0.0.1:8080:8080 \
  -e GH_TOKEN -e GITHUB_MCP_HTTP_TOKEN ghcr.io/tellok/github-cli-mcp:latest --http
```

Use `http://127.0.0.1:8080/mcp` with `Authorization: Bearer <GITHUB_MCP_HTTP_TOKEN>`. Create a random HTTP token of at least 32 characters; **do not reuse the GitHub token**. Use HTTPS or a private authenticated tunnel for remote clients. Requests with a browser Origin are rejected unless it exactly matches `GITHUB_MCP_ALLOWED_ORIGIN`. The adapter runs unprivileged and writes only temporary files for each operation. Requests do not accept credential overrides.

Use a fine-grained token scoped to the intended repositories: **Contents** read or read/write for releases, **Actions** read or read/write for workflows and runs. The server never stores a login or ships credentials. It does not automatically retry writes.

## Releases and images

The publish workflow checks [cli/cli releases](https://github.com/cli/cli/releases) daily. External maintainers can trigger the same check via `repository_dispatch` with event type `github-cli-published` if they have an authorized integration; there is no upstream webhook configured by default. Manual dispatch can rebuild the same version, replacing the existing Release attachment and image tags, not creating a suffix release.

The image packages the official Linux executable, checks the upstream SHA-256 manifest, and uses `scratch` with the runtime, CA certificates, and licenses only. Native Linux amd64 and arm64 tests run before manifest publication. The release bundles a Gateway catalog and includes the upstream changelog.
