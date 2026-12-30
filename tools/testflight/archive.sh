#!/usr/bin/env bash
# Archives the iOS app without a signing key. Runs repository code, so it runs
# in a job that holds no credential (testflight.yml, job archive).
#
#   tools/testflight/archive.sh <checkout to build> <.xcarchive to write> <build number> [<version>]
#
# Without a version the one of the Xcode project applies.
set -euo pipefail

# See tools/ios-upload.sh: Homebrew's rsync breaks the export.
export PATH=/usr/bin:/bin:/usr/sbin:/sbin

here="$(cd "$(dirname "$0")" && pwd)"
source=$1 archive=$2 build=$3 version=${4:-}

settings=("CURRENT_PROJECT_VERSION=$build")
if [[ -n "$version" ]]; then
    if [[ ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
        echo "version '$version' is not of the form X.Y.Z" >&2
        exit 2
    fi
    settings+=("MARKETING_VERSION=$version")
fi

xcodebuild archive -quiet \
    -project "$source/app/FreeReps.xcodeproj" -scheme FreeReps \
    -destination 'generic/platform=iOS' -configuration Release \
    -archivePath "$archive" CODE_SIGNING_ALLOWED=NO "${settings[@]}"

"$here/../check-intent-metadata.sh" "$archive"
/usr/bin/python3 "$here/entitlements.py" sign "$archive" "$source/app"
codesign --verify --deep --strict "$archive/Products/Applications/FreeReps.app"

for bundle in "$archive/Products/Applications/FreeReps.app" \
              "$archive/Products/Applications/FreeReps.app/PlugIns/"*.appex; do
    got="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' -c 'Print :CFBundleVersion' "$bundle/Info.plist" | paste -sd' ' -)"
    echo "$(basename "$bundle"): $got"
    if [[ "${got##* }" != "$build" || ( -n "$version" && "${got%% *}" != "$version" ) ]]; then
        echo "expected version ${version:-of the project}, build $build" >&2
        exit 1
    fi
done
