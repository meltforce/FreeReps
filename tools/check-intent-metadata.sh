#!/usr/bin/env bash
# Fails when the App Intent metadata of an archive contains a word that App
# Store Connect rejects after the upload (ITMS-90626, see ios-upload.sh).
#
#   tools/check-intent-metadata.sh <path to .xcarchive>
set -euo pipefail

actions="$1/Products/Applications/FreeReps.app/Metadata.appintents/extract.actionsdata"
if [[ ! -f "$actions" ]]; then
    echo "no App Intent metadata at $actions" >&2
    exit 1
fi
if grep -q -i -E 'apple|iphone' "$actions"; then
    echo "App Intent metadata contains 'apple' or 'iphone', which App Store Connect rejects (ITMS-90626):" >&2
    strings "$actions" | grep -i -E 'apple|iphone' >&2 || true
    exit 1
fi
