# Downstream auto-mode builds

Enable GitHub Actions in the downstream fork and put the maintained port, its regression tests, and `.github/workflows/build-auto-mode.yml` on the fork's **default branch**. GitHub runs scheduled workflows from that branch. No PAT, registry credentials, or write permissions are required.

**Build latest upstream with auto-mode patch** checks the official `router-for-me/CLIProxyAPI` latest stable release every six hours (UTC). It resolves the release tag to a commit and builds that exact commit. If several releases arrived between checks, only the latest is built. A scheduled run skips a build if the same upstream tag/commit and downstream commit already have an unexpired artifact. A failed build does not block retries. Use **Actions → Build latest upstream with auto-mode patch → Run workflow** to force a rebuild of the current latest release.

The workflow tests `./internal/runtime/executor/...` with live tests disabled and uploads a Linux amd64 tarball under the run's **Artifacts**. It contains `cli-proxy-api`, the example config, license, and `BUILD-INFO` with the upstream tag, SHA and patch fingerprint. The binary uses the hosted Ubuntu runner's native build environment; it is not the upstream GLIBC 2.17 distribution. This workflow does not publish a GitHub Release or image, push tags, or update branches.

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
