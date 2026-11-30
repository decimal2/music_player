import tempfile
import unittest
from pathlib import Path

from package import client_archive


class ReleasePackageTests(unittest.TestCase):
    def test_missing_mpv_python_or_sdk_cannot_produce_an_archive(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            mpv, python = root / "mpv", root / "python"
            mpv.mkdir()
            python.mkdir()
            for missing, file in (("mpv.exe", mpv / "mpv.exe"), ("python.exe", python / "python.exe"),
                                  ("Missing QQ Music SDK", None)):
                with self.subTest(missing=missing), self.assertRaisesRegex(ValueError, missing):
                    client_archive(root, "windows-amd64", mpv, python, "dev", "local")
                if file is not None:
                    file.touch()
            self.assertFalse((root / "music_player-windows-amd64.zip").exists())
