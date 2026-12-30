#!/usr/bin/env python3
"""Carries the entitlements of the iOS app through a build without a key.

The archive is built with CODE_SIGNING_ALLOWED=NO, so that the job that runs
repository code needs no credential. `xcodebuild -exportArchive` keeps only
those entitlements that a signature already holds, and an unsigned archive
would reach TestFlight without HealthKit and the App Group. `sign` therefore
gives every bundle an ad-hoc signature with its own entitlements file, and
`check` compares the exported app with that archive before the upload.

    entitlements.py sign  <.xcarchive> <directory with the app sources>
    entitlements.py check <.xcarchive> <exported .app>
"""
import os
import plistlib
import subprocess
import sys

TEAM = "R43S29F4G5"

# Bundle ID -> CODE_SIGN_ENTITLEMENTS of its target. A bundle that is missing
# here stops the build; without this it would lose its entitlements silently.
ENTITLEMENTS = {
    "com.meltforce.freereps": "Sources/FreeReps/Resources/FreeReps.entitlements",
    "com.meltforce.freereps.widgets": "Sources/FreeRepsWidgets/FreeRepsWidgets.entitlements",
}


def load(path):
    with open(path, "rb") as f:
        return plistlib.load(f)


def bundle_id(bundle):
    return load(os.path.join(bundle, "Info.plist"))["CFBundleIdentifier"]


def bundles(app):
    """The extensions first, then the app: a signature covers what is inside."""
    found = []
    for folder in ("PlugIns", "Extensions"):
        path = os.path.join(app, folder)
        if os.path.isdir(path):
            found += [os.path.join(path, n) for n in sorted(os.listdir(path)) if n.endswith(".appex")]
    return found + [app]


def archived_app(archive):
    path = os.path.join(archive, "Products", "Applications")
    apps = [n for n in os.listdir(path) if n.endswith(".app")]
    if len(apps) != 1:
        sys.exit(f"expected one app in {path}, found {apps}")
    return os.path.join(path, apps[0])


def signed_entitlements(bundle):
    out = subprocess.run(
        ["codesign", "-d", "--entitlements", "-", "--xml", bundle],
        check=True, stdout=subprocess.PIPE,
    ).stdout
    return plistlib.loads(out) if out.strip() else {}


def differences(expected, actual):
    return [f"{key}: expected {value!r}, found {actual.get(key)!r}"
            for key, value in expected.items() if actual.get(key) != value]


def sign(archive, sources):
    for bundle in bundles(archived_app(archive)):
        ident = bundle_id(bundle)
        if ident not in ENTITLEMENTS:
            sys.exit(f"{ident} has no entry in ENTITLEMENTS ({__file__})")
        path = os.path.join(sources, ENTITLEMENTS[ident])
        expected = load(path)
        if "$(" in repr(expected):
            sys.exit(f"{path} contains a build setting, which codesign does not expand")
        subprocess.run(["codesign", "--force", "--sign", "-", "--entitlements", path, bundle], check=True)
        wrong = differences(expected, signed_entitlements(bundle))
        if wrong:
            sys.exit(f"{ident}: " + "; ".join(wrong))
        print(f"{ident}: signed ad hoc with {', '.join(sorted(expected))}")


def check(archive, exported):
    before = {bundle_id(b): signed_entitlements(b) for b in bundles(archived_app(archive))}
    after = {bundle_id(b): signed_entitlements(b) for b in bundles(exported)}
    if before.keys() != after.keys():
        sys.exit(f"bundles differ: archive {sorted(before)}, export {sorted(after)}")
    for ident, expected in before.items():
        actual = after[ident]
        wrong = differences(
            {**expected,
             "application-identifier": f"{TEAM}.{ident}",
             "com.apple.developer.team-identifier": TEAM},
            actual)
        if actual.get("get-task-allow"):
            wrong.append("get-task-allow is set, this is a development signature")
        if wrong:
            sys.exit(f"{ident}: " + "; ".join(wrong))
        print(f"{ident}: kept {', '.join(sorted(expected))}")


if __name__ == "__main__":
    commands = {"sign": sign, "check": check}
    if len(sys.argv) != 4 or sys.argv[1] not in commands:
        sys.exit(__doc__)
    commands[sys.argv[1]](*sys.argv[2:])
