# GitHub CLI MCP

A headless MCP adapter for the original [GitHub CLI](https://cli.github.com/). Read and write commands are exposed by default; there is no write-enable setting. GitHub itself enforces the permissions of the credential in use.

## Original CLI

- `github_cli`: run any original `gh` command, including newly added upstream commands and installed extensions. Pass native argument tokens as `args`, without the `gh` executable.
- The built-in command groups are discovered from the packaged CLI and also appear as separate tools, e.g. `github_cli_issue`, `github_cli_pr`, `github_cli_api`, `github_cli_project`, and `github_cli_secret`. For a group tool, omit the group name from `args`.
- Use `{"args":["--help"]}` or `{"args":["help","reference"]}` with `github_cli`, or pass `--help` to a group tool. Example: `github_cli_issue` with `{"args":["list","--repo","owner/repo","--json","number,title"]}`.
- Native stdin is available as `input`; use it with flags such as `--body-file -` or `--input -`. Results include the exit code, stdout, and stderr. Command output is capped at 2 MiB per stream and the command deadline is 45 seconds; writes are not retried.
- Local checkout, Git, and SSH commands operate inside the container, not on the caller's machine. Optional `cwd` is relative to the container workspace. Flags that read or write files refer to paths in the container; use a dedicated workspace volume for large files, never a host home directory. Git and SSH are packaged, but interactive browser, editor, or TTY flows are not available over headless MCP; pass the command's non-interactive options. CLI configuration and extensions survive across calls in the same running process, not across container replacement.

**Trust boundary:** Configure this only for trusted agents and users. With a broad GitHub token, callers can write or delete GitHub data. Native shell aliases and extensions can execute code inside the container. Do not mount the Docker socket, SSH agent, host credentials, or sensitive host directories into this MCP container. Use a separate low-privilege container and a scoped credential. Known token values are masked in responses, but this is not a data-loss-prevention boundary. Keep the HTTP endpoint authenticated and private.

## Official skills over MCP

The build automatically embeds the upstream [GitHub CLI skills](https://github.com/cli/cli/tree/trunk/skills) from the **same Git tag** as the packaged `gh` binary. It includes `gh` for regular CLI use and `gh-skill` for the `gh skill` command family. Updating the upstream version updates both the CLI and its documentation, without hand-edited skill copies.

- A host supporting [SEP-2640](https://modelcontextprotocol.io/seps/2640-skills-extension) discovers the skills through `skills/list` and `skills/get`, and reads files through `resources/read`. The manifest contains the full upstream frontmatter and SHA-256 digest and byte size for each file.
- A tools-only client or a gateway that does not forward the Skills extension can call `github_get_skill_guide`, e.g. `{"skill":"gh-skill"}`. Omit `file` for `SKILL.md`; only exact published text-file paths are accepted. If you filter tools on a gateway, include this read-only guide tool for the fallback to work.
- Every operational tool description points to its relevant skill before first use for the task. The documentation is read-only; it does not install or execute a skill or grant permissions.

## Typed shortcuts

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

Use a fine-grained token scoped to the intended repositories: **Contents** read or read/write for releases, **Actions** read or read/write for workflows and runs. The image ships no credentials. For headless use, prefer injecting an existing token via the Gateway secret store. It does not automatically retry writes.

## Releases and images

The publish workflow checks [cli/cli releases](https://github.com/cli/cli/releases) daily. External maintainers can trigger the same check via `repository_dispatch` with event type `github-cli-published` if they have an authorized integration; there is no upstream webhook configured by default. Manual dispatch can rebuild the same version, replacing the existing Release attachment and image tags, not creating a suffix release.

The image packages the official Linux executable, checks the upstream SHA-256 manifest, and uses a minimal Alpine runtime with Git, SSH, shell support, CA certificates, and licenses. These dependencies let it run more than API-only commands. Native Linux amd64 and arm64 tests run before manifest publication. The release bundles a Gateway catalog and includes the upstream changelog.

### Native command metadata, generated from the packaged gh version

The image build uses the matching upstream `cli/cli` release tag and exports the
Cobra command tree offline. Each visible runnable native command gets a
`github_gh_…` tool (for example `github_gh_pr_view`). The command summary, native
usage, flags, flag descriptions, static enums, aliases and available `--json`
field names come from upstream. Use `args` for positionals, and `flags` for the
long flag name without `--`. Custom flag formats use their native string
syntax; unknown positional/conditional rules are enforced by gh itself.
The bridge does not infer business output types from documentation or examples.
The structured tool return specifies the command envelope (exit code, stdout,
stderr, encoding and truncation); stdout contains the original CLI format,
which can be selected with the upstream output flags. The raw `github_cli`
and existing group and Release/Actions tools are retained for compatibility.
