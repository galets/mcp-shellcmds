# Releasing from GitHub Actions Artifacts

CI (`.github/workflows/ci.yml`) builds and verifies `linux/amd64` and `linux/arm64` binaries on every push to `master`, pull request targeting `master`, and manual `workflow_dispatch`. It **never** creates a GitHub Release automatically.

Use this runbook to promote a successful CI run into a GitHub Release on demand (for example, when asked: *"release the latest successful build"* or *"release CI run `<RUN_ID>`"*).

## Prerequisites

- `gh` CLI authenticated with write access to `galets/mcp-shellcmds`.
- `git` and `sha256sum` available locally.
- Clean checkout (or use a temporary directory for downloading artifacts so the working tree stays clean).

## Release Steps

### 1. Find and verify the successful CI run

List recent successful `CI` runs on `master`:

```sh
gh run list \
  --repo galets/mcp-shellcmds \
  --workflow ci.yml \
  --branch master \
  --status success \
  --limit 5
```

Inspect the chosen run (replace `<RUN_ID>`):

```sh
gh run view <RUN_ID> --repo galets/mcp-shellcmds
```

Confirm:
- `conclusion` is `success` for all jobs (`checks`, `build-and-verify` for both `linux/amd64` and `linux/arm64`, and `package-checksums`).
- Note the exact `headSha` (`COMMIT_SHA`).

Fetch the `VERSION` file at that exact commit to determine the tag:

```sh
COMMIT_SHA="$(gh run view <RUN_ID> --repo galets/mcp-shellcmds --json headSha --jq .headSha)"
VERSION="$(git show "${COMMIT_SHA}:VERSION" 2>/dev/null || gh api "repos/galets/mcp-shellcmds/contents/VERSION?ref=${COMMIT_SHA}" --jq .content | base64 -d | tr -d '[:space:]')"
TAG="v${VERSION}"
echo "Commit: ${COMMIT_SHA}"
echo "Version: ${VERSION}"
echo "Tag: ${TAG}"
```

Verify that `${TAG}` does not already exist as a release:

```sh
gh release view "${TAG}" --repo galets/mcp-shellcmds && echo "ERROR: release already exists" && exit 1 || true
```

### 2. Download and verify the release bundle

Download the combined `mcp-shellcmds-release` artifact into a temporary directory and verify checksums:

```sh
TMPDIR_REL="$(mktemp -d)"
gh run download <RUN_ID> \
  --repo galets/mcp-shellcmds \
  --name mcp-shellcmds-release \
  --dir "${TMPDIR_REL}"

(cd "${TMPDIR_REL}" && sha256sum -c SHA256SUMS)
```

Expected files in `${TMPDIR_REL}`:
- `mcp-shellcmds-linux-amd64`
- `mcp-shellcmds-linux-arm64`
- `SHA256SUMS`

### 3. Tag the exact commit and publish the GitHub Release

Create the release targeting `${COMMIT_SHA}` (GitHub creates and pushes `${TAG}` automatically when `--target` is passed):

```sh
gh release create "${TAG}" \
  --repo galets/mcp-shellcmds \
  --target "${COMMIT_SHA}" \
  --title "${TAG}" \
  --generate-notes \
  "${TMPDIR_REL}/mcp-shellcmds-linux-amd64" \
  "${TMPDIR_REL}/mcp-shellcmds-linux-arm64" \
  "${TMPDIR_REL}/SHA256SUMS"
```

### 4. Verify and clean up

```sh
gh release view "${TAG}" --repo galets/mcp-shellcmds
rm -rf "${TMPDIR_REL}"
```
