#!/usr/bin/env bash
# Signs an archive with Apple's cloud-managed distribution certificate and
# uploads it to TestFlight. Holds the App Store Connect key, so it runs no code
# from the archive's commit (testflight.yml, job upload).
#
#   SETEC_URL=https://… INTERNAL_ONLY=true tools/testflight/upload.sh <.xcarchive>
#
# The key comes from setec, over the tailnet, and exists only while this runs.
# The first export stays local and is compared with the archive; only then does
# the second one upload.
set -euo pipefail

export PATH=/usr/bin:/bin:/usr/sbin:/sbin

here="$(cd "$(dirname "$0")" && pwd)"
archive=$1

umask 077
work="$(mktemp -d)"
trap 'rm -rf -- "$work"' EXIT

# A new node takes a moment to become known to the server, hence the retries.
secret() {
    curl -fsS --max-time 20 --retry 6 --retry-delay 5 --retry-all-errors \
        -H 'Sec-X-Tailscale-No-Browsers: setec' -H 'Content-Type: application/json' \
        -d "{\"Name\":\"$1\"}" "$SETEC_URL/api/get" | jq -er .Value | base64 --decode
}

key_id="$(secret appstore/api-key-id)"
issuer="$(secret appstore/api-issuer-id)"
echo "::add-mask::$key_id"
echo "::add-mask::$issuer"
secret appstore/api-key-p8 > "$work/key.p8"
if ! grep -q 'BEGIN PRIVATE KEY' "$work/key.p8"; then
    echo "appstore/api-key-p8 is not a .p8 key" >&2
    exit 1
fi

# The Tailscale action points the runner's DNS at the tailnet, which does not
# answer for public names here, so xcodebuild would not find Apple. The tailnet
# is no longer needed; this is the reset the action itself does in its cleanup.
networksetup -setdnsservers Ethernet Empty
networksetup -setsearchdomains Ethernet Empty
if ! curl -sS -o /dev/null --max-time 20 --retry 6 --retry-delay 5 --retry-all-errors \
    https://api.appstoreconnect.apple.com/; then
    echo "App Store Connect is not reachable after leaving the tailnet's DNS" >&2
    exit 1
fi

export_archive() { # export_archive <destination> <output directory>
    cp "$here/../../app/ExportOptions.plist" "$work/options.plist"
    /usr/libexec/PlistBuddy -c "Set :destination $1" \
        -c "Add :testFlightInternalTestingOnly bool ${INTERNAL_ONLY:-true}" "$work/options.plist"
    xcodebuild -exportArchive -archivePath "$archive" -exportPath "$2" \
        -exportOptionsPlist "$work/options.plist" -allowProvisioningUpdates \
        -authenticationKeyPath "$work/key.p8" \
        -authenticationKeyID "$key_id" -authenticationKeyIssuerID "$issuer"
}

export_archive export "$work/export"
unzip -q "$work/export/"*.ipa -d "$work/ipa"
/usr/bin/python3 "$here/entitlements.py" check "$archive" "$work/ipa/Payload/FreeReps.app"

export_archive upload "$work/upload"
echo "uploaded; App Store Connect processes the build before TestFlight offers it"
