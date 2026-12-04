# Releasing torus

This repository releases the `torus` CLI:

| Artifact | Where | Built by |
|---|---|---|
| `torus` CLI | GitHub release assets `torus_linux_amd64`, `torus_linux_arm64`, `checksums.txt`, `checksums.txt.sigstore.json`, `install.sh` | `release.yaml` (goreleaser) |

The hosted results service is built and deployed from its own private
repository. It imports this module at a release tag, so a release also
reaches the site's `/install.sh` once the service bumps to it.

## The flow

```
PR (conventional title) ── CI ──> merge to main
   └─ release-please.yaml: opens/updates the Release PR (CHANGELOG + version)

merge the Release PR
   └─ release-please: tag vX.Y.Z + DRAFT GitHub release
        └─ release.yaml (on refs/tags/vX.Y.Z)
             cli:     goreleaser -> binaries + checksums.txt, cosign keyless
                      -> checksums.txt.sigstore.json, provenance attestation,
                      upload to the draft
             publish: draft -> public (releases/latest moves only now)
```

- **Versioning** is release-please `go` type from 0.1.0: `feat:` bumps the
  minor (pre-1.0), `fix:`/`perf:` the patch, `!`/`BREAKING CHANGE` the
  major once at 1.0. `chore:`/`docs:`/`ci:`/`test:`/`refactor:` release
  nothing. PR titles are checked by `pr-title.yaml`; squash-merge only.
- **Compatibility:** the exported packages (`pkg/...`, `api`) are pre-1.0
  and may change in a minor release. Schema changes within `v1alpha1` stay
  additive (CONTRIBUTING.md).
- **Signing identity**: every signature is made by
  `https://github.com/HyperbolicLabs/torus/.github/workflows/release.yaml@refs/tags/vX.Y.Z`
  with issuer `https://token.actions.githubusercontent.com`. `install.sh`
  verifies the checksums bundle against exactly that.

## Operating it

- **Re-run a failed release**: re-run the failed jobs, or
  `gh workflow run release.yaml --ref vX.Y.Z`. Every step is idempotent.
  Never publish the draft by hand; `publish` does that once the assets
  exist.
- **Local**: `make snapshot` (unsigned CLI assets in `dist/`).

## Repository setup (once)

1. **GitHub repo**: squash merge only, "default to PR title" for the
   squash commit message, auto-merge off. Branch ruleset on `main`:
   require PRs and the checks `gate` (CI) and `conventional-title`,
   `conventional-body` (PR Title).
   Actions: "Read and write permissions" is not needed (workflows declare
   their own `permissions:`), but "Allow GitHub Actions to create and
   approve pull requests" must be ON for release-please's GITHUB_TOKEN
   fallback.
2. **GitHub App** (optional): the secrets `RELEASE_APP_ID` and
   `RELEASE_APP_PRIVATE_KEY` let release-please act as the App, so Release
   PRs get CI without a close/reopen. Without them releases still work.
