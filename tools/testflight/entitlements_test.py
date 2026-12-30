#!/usr/bin/env python3
"""Tests for entitlements.py. Runs in the lint check, on Linux: a stand-in for
codesign on PATH stores the entitlements next to the bundle. The real codesign
runs in the job `archive` of testflight.yml."""
import os
import plistlib
import shutil
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
SOURCES = os.path.join(HERE, "..", "..", "app")
APP = "com.meltforce.freereps"
WIDGETS = "com.meltforce.freereps.widgets"

CODESIGN = """#!/bin/sh
for last; do :; done
if [ "$1" = -d ]; then
    [ ! -f "$last/signed" ] || cat "$last/signed"
else
    cp "$5" "$last/signed"
fi
"""


def write(path, value):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "wb") as f:
        plistlib.dump(value, f)


class Entitlements(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.dir)
        stub = os.path.join(self.dir, "bin", "codesign")
        os.makedirs(os.path.dirname(stub))
        with open(stub, "w") as f:
            f.write(CODESIGN)
        os.chmod(stub, 0o755)
        self.archive = os.path.join(self.dir, "FreeReps.xcarchive")
        self.app = os.path.join(self.archive, "Products", "Applications", "FreeReps.app")
        self.widgets = os.path.join(self.app, "PlugIns", "FreeRepsWidgets.appex")
        write(os.path.join(self.app, "Info.plist"), {"CFBundleIdentifier": APP})
        write(os.path.join(self.widgets, "Info.plist"), {"CFBundleIdentifier": WIDGETS})

    def run_tool(self, *args):
        env = {**os.environ, "PATH": os.path.join(self.dir, "bin") + os.pathsep + os.environ["PATH"]}
        return subprocess.run([sys.executable, os.path.join(HERE, "entitlements.py"), *args],
                              env=env, capture_output=True, text=True)

    def export(self, change=None):
        """An export as Apple signs it: the archive's entitlements plus the
        identifiers from the profile. `change` edits the app's entitlements."""
        self.assertEqual(self.run_tool("sign", self.archive, SOURCES).returncode, 0)
        exported = os.path.join(self.dir, "Payload", "FreeReps.app")
        shutil.copytree(self.app, exported)
        for bundle, ident in ((exported, APP),
                              (os.path.join(exported, "PlugIns", "FreeRepsWidgets.appex"), WIDGETS)):
            path = os.path.join(bundle, "signed")
            with open(path, "rb") as f:
                value = plistlib.load(f)
            value["application-identifier"] = "R43S29F4G5." + ident
            value["com.apple.developer.team-identifier"] = "R43S29F4G5"
            if change and ident == APP:
                change(value)
            write(path, value)
        return self.run_tool("check", self.archive, exported)

    def test_sign_gives_each_bundle_its_own_entitlements(self):
        """Catches a build whose app has no HealthKit, or whose widget lost
        the App Group and shows no data."""
        result = self.run_tool("sign", self.archive, SOURCES)
        self.assertEqual(result.returncode, 0, result.stderr)
        with open(os.path.join(self.app, "signed"), "rb") as f:
            self.assertTrue(plistlib.load(f)["com.apple.developer.healthkit"])
        with open(os.path.join(self.widgets, "signed"), "rb") as f:
            self.assertEqual(plistlib.load(f),
                             {"com.apple.security.application-groups": ["group.com.meltforce.freereps"]})

    def test_sign_refuses_unknown_bundle(self):
        """Catches a new extension that would ship without entitlements
        because nobody added it to the table."""
        write(os.path.join(self.app, "PlugIns", "New.appex", "Info.plist"), {"CFBundleIdentifier": APP + ".new"})
        self.assertIn(APP + ".new", self.run_tool("sign", self.archive, SOURCES).stderr)

    def test_check_accepts_complete_export(self):
        """Catches a check so strict that no build passes."""
        result = self.export()
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_check_rejects_lost_healthkit(self):
        """Catches the upload of an app that can not read Apple Health."""
        result = self.export(lambda e: e.pop("com.apple.developer.healthkit"))
        self.assertEqual(result.returncode, 1)
        self.assertIn("com.apple.developer.healthkit", result.stderr)

    def test_check_rejects_development_signature(self):
        """Catches an export signed for development instead of distribution."""
        result = self.export(lambda e: e.update({"get-task-allow": True}))
        self.assertEqual(result.returncode, 1)
        self.assertIn("get-task-allow", result.stderr)

    def test_check_rejects_missing_extension(self):
        """Catches an export that dropped the widget."""
        self.export()
        exported = os.path.join(self.dir, "Payload", "FreeReps.app")
        shutil.rmtree(os.path.join(exported, "PlugIns"))
        self.assertIn("bundles differ", self.run_tool("check", self.archive, exported).stderr)


if __name__ == "__main__":
    unittest.main()
