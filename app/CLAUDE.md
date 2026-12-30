# iOS App

- Open `app/FreeReps.xcodeproj` in Xcode
- Requires physical device (HealthKit unavailable in Simulator)
- Bundle ID: `com.meltforce.freereps`

## Unit tests

```bash
swift test --package-path app
# without a Swift toolchain, such as in a cloud session (start dockerd first):
docker run --rm -v "$PWD/app:/src:ro" swift:6.1-noble \
    swift test --package-path /src --scratch-path /tmp/build
```

They cover `Sources/FreeReps/Logic`, which `Package.swift` builds without the
rest of the app. Code there imports only Foundation; a decision worth testing
goes behind a protocol or closure on plain data, because HealthKit objects
cannot be created in a test. A new file there also has to be added to
`FreeReps.xcodeproj`. The tests do not run in the Simulator: on the runner of the
check `ios`, no test had started after ten minutes. What HealthKit and the Watch
deliver still has to be checked on a device.

## Uploading a build

```bash
tools/ios-upload.sh                 # archive, check, upload to App Store Connect
tools/ios-upload.sh --export-only   # archive, check, write the .ipa locally
```

Raise `CURRENT_PROJECT_VERSION` first; App Store Connect refuses a build number
it already has. Use the script rather than `xcodebuild -exportArchive`
directly: with Homebrew's rsync on PATH the export fails with "Copy failed",
and the script checks the App Intent metadata for the words App Store Connect
rejects (ITMS-90626). Its header carries both reasons.

## TestFlight without a Mac

```bash
gh workflow run testflight.yml -f ref=<branch> -f version=<X.Y.Z>
```

`.github/workflows/testflight.yml` archives the ref without a key and waits for
the owner's approval in the environment `testflight` before it signs and
uploads. Start it only when the owner asks for a build. The version has to be
above the one in the App Store, which takes no further builds; the build number
is set by the run. Builds are limited to internal testers unless
`internal_only=false`. A new app extension needs an entry in
`tools/testflight/entitlements.py`.

## App Store review server

A submission needs a server the reviewer can reach, because the production
instance is tailnet-only (`archive/DECISIONS.md`, 2026-09-20). It is deployed and
removed with the homelab tool `tools/review-server` — its `README.md` there
governs; nothing about it is restated here:

```bash
~/projects/homelab/tools/review-server/review-server deploy  freereps REVIEW_IMAGE_TAG=<release> REVIEW_DEMO_PASSWORD=<password>
~/projects/homelab/tools/review-server/review-server destroy freereps   # after approval
```

Review notes: host `freereps-test.meltforce.net`; the instance holds 90 days of
generated demo data and has password login, because the reviewer has to use
Sign In. The account is `demo`; its password is the `REVIEW_DEMO_PASSWORD` of
the deploy, kept in setec as `homelab/review-freereps-demo-password` and
entered in App Store Connect under App Review Information. Add a ROADMAP line
to destroy it when the submission goes in, and remove the row when `destroy`
has run.
