# Verify an Alertmanager NG release

Use a specific version throughout. A GitHub release contains signed binaries, Docker archives, an SPDX inventory for each platform, a source archive and a manifest of registry digests. Use the SHA-256 digest as the deployment reference. Registry tags can move.

The project’s OpenPGP **primary key fingerprint** is `793B63AC8A7483AC549D54EC4ABE3EF80D4B4F33`. Confirm it through a trusted copy of [the public key](signing-key.asc) or an independent channel before trusting a download. Keep the fingerprint pinned across signing subkey rotations. Investigate any mismatch before continuing.

## 1. Verify the release and its manifest

Use an authenticated [GitHub CLI](https://cli.github.com/), Bash, GnuPG, jq, GNU coreutils, [Cosign](https://docs.sigstore.dev/cosign/system_config/installation/) and Docker. Run the examples in order in one Bash shell. Change `tag` to the release being installed.

```bash
set -euo pipefail
repo=alfanick/alertmanager-ng
tag=v0.1.0
key=793B63AC8A7483AC549D54EC4ABE3EF80D4B4F33
cd "$(mktemp -d)"
echo "Verification directory: $PWD"

gh release verify "$tag" --repo "$repo"
gh release download "$tag" --repo "$repo" -p signing-key.asc \
  -p SHA256SUMS -p SHA256SUMS.asc -p images.json -p images.json.asc

fingerprint=$(gpg --batch --show-keys --with-colons signing-key.asc |
  awk -F: '$1=="pub"{p=1;next} p&&$1=="fpr"{print $10;p=0}')
test "$fingerprint" = "$key"
gpg --batch --dearmor -o pinned.gpg signing-key.asc
gpgv --keyring "$PWD/pinned.gpg" SHA256SUMS.asc SHA256SUMS
gpgv --keyring "$PWD/pinned.gpg" images.json.asc images.json
sha256sum --check --ignore-missing SHA256SUMS

revision=$(gh api "repos/$repo/commits/$tag" --jq .sha)
image="ghcr.io/$repo"
jq -e --arg image "$image" --arg tag "$tag" --arg revision "$revision" '
  .image==$image and ("v"+.version)==$tag and .revision==$revision and
  (.platforms|keys)==["amd64","arm64"] and
  ([.index,.platforms[]]|all(test("^sha256:[0-9a-f]{64}$")))
' images.json
```

The fingerprint test rejects extra primary keys. `gpgv` uses the isolated public keyring. The first checksum pass covers the files downloaded so far. Check the signed release’s version and Git revision to guard against accidental use of an older, correctly signed manifest.

## 2. Verify the registry and pull by digest

Check the exact GitHub Actions workflow identity, OIDC issuer and transparency log proof for the index and both platform manifests. The index permits Docker to select the appropriate architecture. Keep the printed reference in your deployment configuration.

```bash
identity="https://github.com/$repo/.github/workflows/ci.yml@refs/heads/main"
for digest in $(jq -r '.index,.platforms.amd64,.platforms.arm64' images.json); do
  cosign verify --certificate-identity "$identity" \
    --certificate-oidc-issuer https://token.actions.githubusercontent.com \
    "$image@$digest" >/dev/null
done
ref="$image@$(jq -r .index images.json)"
gh attestation verify "oci://$ref" --repo "$repo"
docker pull "$ref"
printf 'Verified reference: %s\n' "$ref"
```

## 3. Check a downloadable archive

To deploy without registry access, run steps 1 and 3 on a connected system, then transfer the verified Docker archive. Verify its signature again at the destination using the pinned public key. The archive can be loaded with `docker load`, which produces a local version tag. Docker may omit a registry digest on a locally loaded image.

```bash
case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo 'No release for this platform' >&2; exit 1 ;;
esac
base="alertmanager-ng-$tag-linux-$arch"
for file in "$base.docker.tar.gz" "$base.tar.gz" "$base.spdx.json" \
            "alertmanager-ng-$tag-source.tar.gz"; do
  gh release download "$tag" --repo "$repo" -p "$file" -p "$file.asc"
  gpgv --keyring "$PWD/pinned.gpg" "$file.asc" "$file"
  awk -v file="$file" '$2==file' SHA256SUMS | sha256sum --check -
  gh attestation verify "$file" --repo "$repo"
done
docker load -i "$base.docker.tar.gz"
tar -xzf "$base.tar.gz"
"$base/amtool" check-config "$base/alertmanager.yml"
```

The source archive includes redistribution notices and corresponding unmodified MPL sources. Use the signed `-source.tar.gz` asset when auditing the release. GitHub also offers automatically generated source snapshots with different contents.

## 4. Verify the Git tag independently

From the same verification directory, use a temporary GnuPG home to restrict the set of accepted keys. The tag must match the revision in the signed manifest.

```bash
(
  export GNUPGHOME
  GNUPGHOME=$(mktemp -d)
  gpg --batch --import signing-key.asc
  git init -q source
  git -C source fetch --depth=1 "https://github.com/$repo.git" \
    "refs/tags/$tag:refs/tags/$tag"
  git -C source verify-tag "$tag"
  test "$(git -C source rev-parse "$tag^{commit}")" = "$revision"
)
```

For an upgrade, retain the prior verified digest and snapshot the configuration and persistent data before switching. See the [operator guide](delivery.md) for deployment requirements and [maintenance notes](maintenance.md) for the release process.
