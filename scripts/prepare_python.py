#!/usr/bin/env python3
"""Prepare the release runner's relocatable CPython and QQ Music SDK."""
import argparse
import platform
import subprocess
import sys
import tarfile
import tempfile
from pathlib import Path

from prepare_mpv import fetch, verify_sha256

ROOT = Path(__file__).resolve().parents[1]
RELEASE = "https://github.com/astral-sh/python-build-standalone/releases/download/20260414/"
ASSETS = {
    "linux-amd64": ("x86_64-unknown-linux-gnu", "13d3b6d15f4c3c1dd1955a3c81e06bdc5aef4cb5cb65076878374948be3b0412"),
    "windows-amd64": ("x86_64-pc-windows-msvc", "b84dce293464cfd366ee792a3d5b42abe5174fc9cce733ba895b3ef467cb3161"),
}
# Go starts this interpreter with -B so a portable install also works on a
# read-only drive. Ship bytecode for the actual import path; ZIP timestamps can
# change when Windows extracts files, so use hash-based caches.
WARM_SDK = """
from importlib.metadata import version
from pathlib import Path
import py_compile
import sys
import qqmusic_api
from qqmusic_api import Client, Credential

root = Path(sys.base_prefix)
assert version("qqmusic-api-python") == "0.9.0" and Path(qqmusic_api.__file__).is_relative_to(root)
for module in list(sys.modules.values()):
    source = Path(getattr(module, "__file__", "") or "")
    if source.suffix == ".py" and source.is_relative_to(root):
        py_compile.compile(str(source), dfile=str(source.relative_to(root)), doraise=True,
                           invalidation_mode=py_compile.PycInvalidationMode.CHECKED_HASH)
"""


def prepare(target: str, dest: Path, archive: Path | None) -> None:
    system = {"linux": "linux", "win32": "windows"}.get(sys.platform)
    if target != f"{system}-amd64" or platform.machine().lower() not in ("amd64", "x86_64"):
        raise ValueError(f"Prepare {target} on its native platform so compiled SDK dependencies can be tested")
    triple, digest = ASSETS[target]
    filename = f"cpython-3.13.13+20260414-{triple}-install_only_stripped.tar.gz"
    with tempfile.TemporaryDirectory(dir=dest.parent) as tmp:
        stage = Path(tmp)
        url = RELEASE + filename.replace("+", "%2B")
        if archive is None:
            archive = stage / filename
            fetch(url, archive)
        verify_sha256(archive, digest)
        with tarfile.open(archive) as tar:
            tar.extractall(stage, filter="data")
        runtime = stage / "python"
        python = runtime / ("python.exe" if system == "windows" else "bin/python3")
        # Use the bundled interpreter's wheel tags, stdlib and site-packages.
        # No virtual environment or interpreter entries bound to the CI host.
        subprocess.run([str(python), "-I", "-B", "-m", "pip", "install", "--only-binary=:all:",
                        "--no-cache-dir", "--disable-pip-version-check", "--no-compile",
                        "--no-warn-script-location", "-r", str(ROOT / "internal/account/requirements.txt")], check=True)
        subprocess.run([str(python), "-I", "-B", "-c", WARM_SDK], check=True)
        (runtime / "PYTHON-SOURCE.txt").write_text(
            f"Runtime: {url}\nSHA-256: {digest}\n"
            "Python: https://github.com/python/cpython/tree/v3.13.13\n"
            "QQ Music SDK: https://pypi.org/project/qqmusic-api-python/0.9.0/\n",
            encoding="utf-8",
        )
        runtime.rename(dest)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--target", choices=ASSETS, required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--archive", type=Path, help="already downloaded CPython archive for an offline build")
    args = parser.parse_args()
    output = args.output.resolve()
    if output.exists():
        parser.error(f"output already exists: {output}")
    output.parent.mkdir(parents=True, exist_ok=True)
    prepare(args.target, output, args.archive)
