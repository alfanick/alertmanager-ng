# Maintaining Alertmanager NG

[Alertmanager](https://github.com/prometheus/alertmanager) supplies the upstream source and history. NG keeps the original Go module path. `VERSION` identifies upstream, `ng/UPSTREAM` records its stable tag and exact commit, and `ng/VERSION` identifies this distribution. Increment the latter using three numeric components without a leading `v`. Signed release tags add the `v` prefix.

## Build and test

Use a full Git clone on Linux with Bash, Docker, GNU coreutils, GNU Make, Git, GnuPG, Python 3, ShellCheck, curl, jq, Node from `.nvmrc` and Go 1.27.5. The release workflow uses native Ubuntu 24.04 amd64 and arm64 runners. A local build uses the native Linux architecture. Work in a clean clone with no existing `dist/` artifacts.

```bash
git clone https://github.com/alfanick/alertmanager-ng.git
cd alertmanager-ng
export GOTOOLCHAIN=go1.27.5
make ui-elm ui-mantine
make -C ui/mantine-ui test
(cd ui/app && npx --no-install elm-test)
python3 ng/ci/licenses.py --check
ng/ci/test
go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./cmd/...
RUN_INTEGRATION=1 ng/ci/build
```

`ng/ci/test` checks the pin and original notices, verifies modules, runs vet, builds the acceptance-test binaries, checks example configurations, runs Go tests and focused race tests, then checks the workflows, shell scripts and upstream updater. `ng/ci/build` produces binaries and a Docker archive in `dist/`. It loads the archive, checks configuration, readiness, API version and metrics, and runs `ng/integration` on amd64 when requested. It also produces the source archive on amd64. The local Docker build uses the project's versioned tag. Run it on a disposable builder to avoid replacing a local deployment tag.

The image uses a scratch filesystem, static binaries with embedded time zone data, the builder’s CA bundle and non-root UID/GID 65534. Keep `/alertmanager` writable for the process. The release workflow also generates per-platform SPDX inventories and rehearses signing with a disposable key. See [verification](verification.md) for artifact names and verification commands.

### Redistribution notices

After updating dependencies, rebuild both UIs, run `python3 ng/ci/licenses.py`, review the changes and commit `ng/licenses/` alongside the relevant lockfiles. The generator inspects the modules linked for both architectures, the Elm dependency graph, the bundled Mantine inventory and production Elm UI npm packages. For npm distributions without license texts, review the corresponding upstream license, preserve its source URL in `ng/licenses/frontend/` and update the versioned supplement. New licensing obligations require human review. The source archive includes the unmodified Go modules identified as containing MPL notices.

Keep `LICENSE`, `NOTICE` and `COPYRIGHT.txt` intact when rebasing. Retain upstream attribution and mark NG changes. Review any changes to upstream notices even when a patch applies cleanly.

## Following upstream

[Track upstream](../.github/workflows/track.yml) runs daily at 04:17 UTC and on demand from `main`.

```bash
gh workflow run track.yml --ref main
gh run list --workflow track.yml
```

1. The planner reads the latest published stable GitHub release, fetches its exact tag, checks the GitHub commit and verifies the upstream `VERSION`. The planner executes the trusted updater on `main` only.
2. The updater replays the cumulative NG diff from the previous pin onto the new commit with a three-way Git apply in a temporary index. Upstream workflows remain inert copies in `ng/upstream-workflows/`. Only the current NG workflows remain active. A two-parent commit preserves both histories without rewriting published refs.
3. A candidate bumps the NG patch version and records the new pin. The updater opens a PR on `automation/upstream-vX.Y.Z`. A repeated run can reuse an unchanged candidate. A human-modified branch or closed proposal is left alone.
4. An isolated read-only workflow builds and tests the exact candidate. A stable patch on the same major and minor line is eligible for automatic merge if checks pass and protected files are unchanged. The merge checks the PR head and current base, then explicitly dispatches the release workflow for the resulting merge commit. This explicit dispatch handles GitHub’s suppression of push workflows initiated with `GITHUB_TOKEN`.
5. Larger updates and sensitive path changes require manual review. A conflict opens a tracking PR with a report under `ng/conflicts/`. Resolve it before merging. A failed build or stale candidate stays open for investigation.
6. A separate read-only canary rehearses the replay and Go tests on upstream `main`. It has no publication role. A daily key check alerts through the workflow result if the signing subkey approaches expiry.

To resolve a conflict, check out its PR branch in a clean clone, fetch the recorded upstream tag, and merge with `git merge --no-ff --no-commit FETCH_HEAD`. Resolve the source conflicts, retain the NG workflows, refresh the inert workflow copies and remove the conflict report. Update both NG pins, review licenses and rerun the full test sequence. Use a merge commit to preserve the upstream parent. Squashing a rebase PR discards the ancestry required for the next update.

## Repository settings

- Protect `main` and require the `NG validation` status on PRs. Allow merge commits. Enable Actions to create PRs. Ordinary PR jobs have read-only repository access. The separate status workflow reads GitHub event metadata on the default branch, including for fork PRs, without checking out candidate code.
- Enable immutable GitHub releases **before** publishing. Restrict deployments for `registry`, `signing` and `github-pages` to `main`. Use GitHub Actions as the Pages source. Configure package access so the repository can publish to `ghcr.io/alfanick/alertmanager-ng`. Check that anonymous pulls work after initial publication.
- In the `signing` environment, set the `GPG_FINGERPRINT` variable to the uppercase primary fingerprint. Set `GPG_PRIVATE_KEY` to the armored export of the protected signing subkey only, and `GPG_PASSPHRASE` to its passphrase using the environment's secret store. Keep the primary secret key offline. The registry signing workflow obtains ephemeral Sigstore credentials through GitHub OIDC.
- Review changes to workflows, signing scripts, the public key, the Docker recipe and permissions carefully. Require full commit SHAs on external Actions. Never grant a PR access to the signing environment.

## Publication and recovery

A push to `main` that increases `ng/VERSION` runs [CI and release](../.github/workflows/ci.yml). Place optional release notes in `ng/releases/vX.Y.Z.md`. The first push with no previous version runs verification only. Dispatch the first publication explicitly.

```bash
git fetch origin main
rev=$(git rev-parse origin/main)
gh workflow run ci.yml --ref main -f operation=publish -f expected_sha="$rev"
gh run list --workflow ci.yml
```

The registry job loads the two tested Docker archives, pushes staging images, assembles the index and signs the index and both platform digests with Cosign. It verifies the signatures before passing `images.json` to the signing job. GitHub attestations bind the index and release subjects to the workflow.

The protected signing job signs the annotated tag, release assets, digest manifest and checksum list. It validates the signatures, uploads a draft, downloads and compares every asset, then publishes and checks immutability. Promotion validates the signed release manifest, verifies the index, refuses to replace a different versioned digest and updates `latest` only for the current release. Finally the Pages workflow publishes `ng/site/` with the signed download metadata.

| Failure | Recovery |
| --- | --- |
| Tests or registry staging failed before tagging | Fix the issue and rerun verification. Use `operation=publish` for an unissued version with no new version bump. |
| An unpublished tag or draft exists | Check the tag signature, commit and draft first. Retry publication on that exact commit. The publisher refuses a mismatched target. If the source must change, advance to a fresh version and investigate the stale draft. |
| The immutable release exists, but promotion or Pages failed | Run `gh workflow run ci.yml --ref main -f operation=rebuild` while `ng/VERSION` still names that release. This validates again and promotes the signed digest without replacing the release. |
| A released build is faulty | Roll back deployments to the prior verified digest and restore a compatible data snapshot if needed. Publish a corrected version. Preserve the affected release and document the issue. |

After every release, [verify the signatures](verification.md) from a fresh environment, check the Pages download metadata and confirm both platform digests. An image registry tag is a convenience pointer. Consumers should retain the verified digest.

## Signing key rotation

1. Back up encrypted primary key material and revocation information outside Git and Actions. Test recovery on an isolated machine.
2. Before expiry, use the offline primary key to certify a new signing-only subkey. Keep historical public subkeys on the certificate for old releases.
3. Update `ng/signing-key.asc` in a reviewed PR, replace the protected subkey export and passphrase in the signing environment, and publish a fresh version. Preserve the pinned primary fingerprint unless the primary key itself changes.
4. Verify the new release against the pinned primary key and confirm the intended subkey signed it. For a primary key migration, announce the new fingerprint through independent trusted channels and update the documented pin.
5. On suspected compromise, stop publishing, revoke the affected key, communicate the affected versions and re-establish trust before resuming. Preserve evidence and avoid overwriting previously published artifacts.
