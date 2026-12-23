# GitHub Action Buildkite Plugin

Runs a JavaScript GitHub Action, unmodified, as a Buildkite step.

```yaml
steps:
  - label: "Close stale PRs"
    secrets:
      GITHUB_APP_ID: my_app_id
      GITHUB_APP_PRIVATE_KEY: my_app_private_key
    plugins:
      - altana-ai/create-github-app-token#<commit>:
          app-id: "$$GITHUB_APP_ID"
          private-key: "$$GITHUB_APP_PRIVATE_KEY"
          permission-issues: write
          permission-pull-requests: write
      - altana-ai/github-action#<commit>:
          uses: actions/stale@5bef64f19d7facfb25b37b414482c7164d639639 # v9.1.0
          with:
            days-before-stale: 30
            days-before-close: 7
```

The agent needs `git`, `curl`, Node 24 and `buildkite-agent`, on Linux or macOS. The hook downloads the plugin's binary from its
GitHub release and checks it against `checksums.txt`, so pinning the plugin to a commit pins the binary too.

## Options

| Option | Default | Meaning |
|---|---|---|
| `uses` | required | `owner/repo[/path]@<full commit SHA>`. Tags and branches are rejected. |
| `with` | | The action's inputs. |
| `env` | | Extra environment variables for the action. |
| `token-env` | `GITHUB_TOKEN` | Variable holding the value of `github.token`. |
| `repository` | the pipeline's | Repository to act on, as `owner/repo`. |
| `event-name` | derived | `pull_request`, `push`, `schedule` or `workflow_dispatch`, from how the build started. |
| `event-path` | | A real webhook payload, to replace the minimal one built from the job. |
| `actor` | | GitHub login to report as the actor. |
| `node` | `node` | Path to Node 24. |
| `annotations` | `errors` | `none`, `errors` or `all`. |
| `debug` | `false` | Show debug messages. |

A `with` or `env` value that is exactly `$NAME` or `${NAME}` is read from that variable and redacted. Write it as `$$NAME` in
pipeline YAML, so Buildkite does not interpolate it. `${{ }}` expressions are rejected there.

## What differs from GitHub

- Docker and composite actions are rejected.
- The cache, artifact and OIDC services do not exist, so actions that need them fail or degrade.
- Outputs are not passed on. Only their names are logged, because some actions put their token in an output.
- `GITHUB_RUN_ID` is the Buildkite build number, so links that actions build from it do not work.
- On a pull request, `GITHUB_REF` is `refs/pull/N/merge` but `GITHUB_SHA` is the commit Buildkite checked out.
- Problem matchers are ignored.
- After a cancel, `main` is stopped early enough for `post` to run within `BUILDKITE_CANCEL_SIGNAL_TIMEOUT`.

The action's environment is an allowlist without the agent token. That is not a sandbox: the action runs as the agent's
user, so pin and review actions as you would any dependency.

## Development

`go test ./...` runs the unit tests and drives `hooks/command` against fixture actions. It leaves a local build in `bin/`, which
the hook prefers over the release.

To release: set `VERSION`, run `scripts/build-release`, and commit the result. Then tag that commit `v<VERSION>` and attach the
files in `dist/` to its GitHub release. `scripts/build-release --check` confirms the checksums match the source.
