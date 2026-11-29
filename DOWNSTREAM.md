# Downstream auto-mode builds

Download the latest tested Linux amd64 build from the public fork, without a token or an outer ZIP:

```bash
curl -fL --retry 3 -o cli-proxy-api-linux-amd64.tar.gz \
  https://github.com/lucifer9/CLIProxyAPI/releases/latest/download/cli-proxy-api-linux-amd64.tar.gz
```

The URL starts working after the first successful publication. The tarball contains `cli-proxy-api`, the example config, license, and `BUILD-INFO` with the upstream tag, SHA and patch fingerprint. The binary uses the hosted Ubuntu runner's native build environment; it is not the upstream GLIBC 2.17 distribution.

**Build latest upstream with auto-mode patch** runs only from the default branch of `lucifer9/CLIProxyAPI`. Every six hours (UTC) it checks the latest official stable release, resolves its tag to a commit, and tests `./internal/runtime/executor/...` on the patched source with live tests disabled. It skips intervening versions. A scheduled run skips the build only if the fork's **Latest** release already matches the upstream tag/commit and downstream commit and has the uploaded tarball. Use **Actions → Build latest upstream with auto-mode patch → Run workflow** on `main` to force a rebuild.

Only the separate publish job has `contents: write`. It uses the built-in `GITHUB_TOKEN` (no PAT), uploads the tarball to a new fork release and marks it **Latest** after upload. The release tag identifies both source revisions and the workflow run/attempt; older releases remain intact. A failed build or upload does not replace the previous public download. The Actions artifact is only a temporary handoff between jobs. No upstream releases, issues, PRs, or branches are modified.

## Updating the patch

The four ported Go files are the source of truth. The build script diffs only those paths against the pinned maintenance baseline (`v8.1.8`) and applies the resulting patch to a separate clean upstream checkout. Keep the new test file in the downstream repository. Do not merge newer upstream code into those four paths without also updating the baseline; otherwise unrelated upstream changes become part of the patch. A conflict or regression stops the build before upload. If upstream has implemented the behavior, verify the regressions on the unpatched release before retiring the corresponding changes.

For non-first-party Claude Messages routes the port intentionally drops the top-level `safeguards` field **even if a payload rule sets it**. Configuring this Anthropic-only field on such a route is considered a configuration error. First-party routes keep it. This exception does not apply to `count_tokens` bodies.

To reproduce locally from the downstream root, use an empty scratch directory. The script modifies only the disposable upstream checkout's source and index, not the downstream index:

```bash
scratch=$(mktemp -d)
tag=v8.1.8
git clone --depth 1 --branch "$tag" https://github.com/router-for-me/CLIProxyAPI.git "$scratch/upstream"
bash .github/scripts/build-auto-mode.sh "$scratch/upstream" "$tag" "$scratch/dist"
```

Local builds target the current Go platform. The downstream clone must contain the maintenance baseline commit.
