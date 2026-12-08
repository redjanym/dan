# Releasing Dan

A release is one Git tag. Pushing `vX.Y.Z` runs [`.github/workflows/release.yml`](../.github/workflows/release.yml), which:

1. **CLI**: GoReleaser builds `dan` for macOS and Linux (amd64 and arm64) and creates the GitHub release with `dan_X.Y.Z_<os>_<arch>.tar.gz` archives and `checksums.txt`.
2. **App**: a macOS runner (Intel, `macos-15-intel`) builds a universal `Dan.app`, signs it (and notarizes it if the secrets below exist), and uploads `Dan.dmg` and `Dan.zip` to the same release.
3. **Homebrew**: generates `Formula/dan.rb` and `Casks/dan-app.rb` from the release checksums and pushes them to the tap repository.

```bash
git tag v0.1.0
git push origin v0.1.0
```

Tags with a hyphen (`v0.2.0-beta.1`) are published as pre-releases and don't update Homebrew.

The landing page link `releases/latest/download/Dan.dmg` always points to the newest non-pre-release.

## One-time setup

### 1. Make the repository public

Release downloads, the Homebrew formula and cask, and the landing page's download links only work for everyone when `redjanym/dan` is public. While it is private, only signed-in collaborators can download assets, and `brew install` fails for everyone else.

### 2. Create the Homebrew tap

Create a **public** repository named `redjanym/homebrew-tap` with a README so it has a default branch. The `homebrew-` prefix is what lets users write `brew install redjanym/tap/dan`.

To use a different repository, set the Actions variable `HOMEBREW_TAP_REPO` (Settings › Secrets and variables › Actions › Variables) to `owner/name`.

### 3. Give the workflow access to the tap

Create a fine-grained personal access token:

- Repository access: only `redjanym/homebrew-tap`
- Permissions: **Contents: Read and write**

Save it in `redjanym/dan` as the Actions secret `HOMEBREW_TAP_GITHUB_TOKEN`. Without it, releases still work but the Homebrew job prints a warning and skips the push.

### 4. Turn on GitHub Pages

In Settings › Pages, set **Source** to **GitHub Actions**. [`.github/workflows/pages.yml`](../.github/workflows/pages.yml) deploys `site/` whenever it changes on `main`, and you can also run it by hand from the Actions tab. The site is served at `https://redjanym.github.io/dan/`. Pages on a private repository needs a paid GitHub plan.

### 5. Signing and notarization (optional, recommended)

Without these secrets the app is ad-hoc signed. It runs, but macOS Gatekeeper blocks the first launch until the user clicks **Open Anyway** in System Settings › Privacy & Security, and the cask shows a note saying so.

With an Apple Developer account ($99/year), add these Actions secrets:

| Secret | Value |
| --- | --- |
| `MACOS_CERTIFICATE_P12` | Your **Developer ID Application** certificate and private key, exported from Keychain Access as `.p12`, then base64-encoded: `base64 -i cert.p12 \| pbcopy` |
| `MACOS_CERTIFICATE_PASSWORD` | The password you set when exporting the `.p12` |
| `MACOS_SIGN_IDENTITY` | The identity name, for example `Developer ID Application: Your Name (TEAMID1234)` |
| `APPLE_ID` | The Apple ID email used for notarization |
| `APPLE_TEAM_ID` | Your 10-character team ID |
| `APPLE_APP_PASSWORD` | An [app-specific password](https://support.apple.com/en-us/102654) for that Apple ID |

With the first three, the app is signed with your Developer ID and the hardened runtime. With all six, the DMG is also notarized and stapled, and Gatekeeper opens it without warnings.

## Building locally

```bash
# CLI snapshot (no publishing)
goreleaser release --snapshot --clean --skip=publish

# App
cd app
VERSION=0.1.0 ./scripts/build-app.sh
SIGN_IDENTITY="Developer ID Application: …" NOTARIZE=1 APPLE_ID=… APPLE_TEAM_ID=… APPLE_APP_PASSWORD=… VERSION=0.1.0 ./scripts/build-app.sh

# Homebrew files from a release's checksums
scripts/homebrew/formula.sh 0.1.0 dist/checksums.txt > dan.rb
scripts/homebrew/cask.sh 0.1.0 "$(shasum -a 256 app/build/Dan.zip | cut -d' ' -f1)" 1 > dan-app.rb
```

## Continuous integration

[`.github/workflows/ci.yml`](../.github/workflows/ci.yml) runs on every push and pull request:

- **cli**: `gofmt`, `go vet` and `go test -race` on Linux.
- **goreleaser**: `goreleaser check` and a snapshot build, then generates the formula from the snapshot's checksums and runs `dan version`.
- **macos**: Go tests, `swift test`, and a full `build-app.sh`. The unsigned `Dan.app` is uploaded as a workflow artifact.

Both macOS jobs run on `macos-15-intel`, because jobs on GitHub's arm64 macOS runners were often cancelled before a runner picked them up. The app is still built for both Apple silicon and Intel. GitHub is retiring its Intel macOS images, so switch back to `macos-15` (or newer) when that happens.

macOS runners use 10 times as many Actions minutes as Linux runners on private repositories. They are free on public ones.
