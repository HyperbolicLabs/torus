# Releasing and deploying torus

Two artifacts ship from this repo:

| Artifact | Where | Built by |
|---|---|---|
| `torus` CLI | GitHub release assets `torus_linux_amd64`, `torus_linux_arm64`, `checksums.txt`, `checksums.txt.sigstore.json`, `install.sh` | `release.yaml` (goreleaser) |
| `torus-server` image | `ghcr.io/hyperboliclabs/torus-server` | `image.yaml` (main), `release.yaml` (tags) |

## The flow

```
PR (conventional title) ── CI ──> merge to main
   │
   ├─ image.yaml:    torus-server:sha-<7> + :main ─> deploy.yaml ─> staging
   │
   └─ release-please.yaml: opens/updates the Release PR (CHANGELOG + version)

merge the Release PR  (this is the prod gate)
   └─ release-please: tag vX.Y.Z + DRAFT GitHub release
        └─ release.yaml (on refs/tags/vX.Y.Z)
             cli:     goreleaser -> binaries + checksums.txt, cosign keyless
                      -> checksums.txt.sigstore.json, provenance attestation,
                      upload to the draft
             image:   torus-server:vX.Y.Z + :X.Y.Z (amd64+arm64), cosign
                      signed, provenance attestation
             publish: draft -> public (releases/latest moves only now)
             deploy:  deploy.yaml -> prod
```

- **Staging** runs the newest main build. **Prod** runs the newest release.
  Nothing else promotes.
- **Versioning** is release-please `go` type from 0.1.0: `feat:` bumps the
  minor (pre-1.0), `fix:`/`perf:` the patch, `!`/`BREAKING CHANGE` the
  major once at 1.0. `chore:`/`docs:`/`ci:`/`test:`/`refactor:` release
  nothing. PR titles are checked by `pr-title.yaml`; squash-merge only.
- **Rollout** of the hosted service (torus.hyperbolic.ai) is a commit, not
  a controller: `deploy.yaml` commits the new image tag to the private
  repository the deployment is configured in, using a GitHub App token.
  Without the App secrets (forks, self-hosters) it logs "deploy skipped"
  and does nothing; building and releasing work the same either way.
- **Signing identity**: every signature is made by
  `https://github.com/HyperbolicLabs/torus/.github/workflows/release.yaml@refs/tags/vX.Y.Z`
  with issuer `https://token.actions.githubusercontent.com`. `install.sh`
  verifies the checksums bundle against exactly that. To verify the image:
  `cosign verify ghcr.io/hyperboliclabs/torus-server:vX.Y.Z --certificate-identity-regexp '^https://github.com/HyperbolicLabs/torus/\.github/workflows/release\.yaml@refs/tags/' --certificate-oidc-issuer https://token.actions.githubusercontent.com`
  (main images are signed by `image.yaml@refs/heads/main`), or
  `gh attestation verify oci://ghcr.io/hyperboliclabs/torus-server:vX.Y.Z -R HyperbolicLabs/torus`.

## Operating it

- **Roll back prod**: revert the deploy commit in the deployment repo.
  Prod never moves backwards on its own (re-running an old release is a
  no-op for the deploy step), so the next release moves it forward again.
  Database migrations must therefore stay backward compatible with the
  previous release.
- **Re-run a failed release**: re-run the failed jobs, or
  `gh workflow run release.yaml --ref vX.Y.Z`. Every step is idempotent.
  Never publish the draft by hand; `publish` does that once the assets and
  the image both exist.
- **Deploy by hand**: `gh workflow run deploy.yaml -f environment=staging -f tag=sha-abc1234`.
- **Local**: `make image` (server image), `make image BINARY=torus`,
  `make snapshot` (unsigned CLI assets in `dist/`).

## Repository setup (once)

1. **GitHub repo**: squash merge only, "default to PR title" for the
   squash commit message, auto-merge off (the Release PR is the prod
   gate). Branch ruleset on `main`: require PRs and the checks `gate` (CI)
   and `conventional-title`, `conventional-body` (PR Title).
   Actions: "Read and write permissions" is not needed (workflows declare
   their own `permissions:`), but "Allow GitHub Actions to create and
   approve pull requests" must be ON for release-please's GITHUB_TOKEN
   fallback.
2. **GitHub App** (optional): the secrets `RELEASE_APP_ID` and
   `RELEASE_APP_PRIVATE_KEY` let release-please act as the App (so Release
   PRs get CI without a close/reopen) and let `deploy.yaml` roll out.
   Without them builds and releases still work.
3. **GHCR**: after the first `image.yaml` run creates
   `ghcr.io/hyperboliclabs/torus-server`, set the package visibility to
   **Public** and link it to the repo (package settings -> "Manage Actions
   access": torus, role Write).

Running a server also needs a pepper (`TORUS_PEPPER`): 64 random bytes,
e.g. `openssl rand -base64 64 | tr -d '\n'`, kept in your secret store and
generated independently per environment. Never copy one environment's
pepper to another and never rotate it casually: it keys every published
hardware identity.
