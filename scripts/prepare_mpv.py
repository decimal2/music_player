#!/usr/bin/env python3
"""Prepare a pinned mpv runtime for the release runner's platform."""
import argparse
import hashlib
import shutil
import subprocess
import tempfile
from pathlib import Path

WINDOWS_RELEASE = "https://github.com/mpv-player/mpv/releases"
LINUX_RELEASE = "https://github.com/pkgforge-dev/mpv-AppImage/releases"
LINUX_TAG = "v0.42.0%402026-11-07_1794059289"
SOURCE = "https://github.com/mpv-player/mpv/tree/v0.42.0"
COPYRIGHT = "https://raw.githubusercontent.com/mpv-player/mpv/v0.42.0/Copyright"
ASSETS = {
    "windows-amd64": (
        WINDOWS_RELEASE + "/download/v0.42.0/mpv-v0.42.0-x86_64-w64-mingw32-full.zip",
        "c7d4ff6a67dd33659f71d81efa56335fea2213c7522fd67235f3abf0d9ea1dbd",
    ),
    "linux-amd64": (
        LINUX_RELEASE + f"/download/{LINUX_TAG}/mpv-v0.42.0-anylinux-x86_64.AppImage",
        "c9c367a4038e85b8061ecf974521f56692f68df06f3b2cc37990ab1f43ed6203",
    ),
}


def verify_sha256(path: Path, expected: str) -> None:
    digest = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(chunk)
    if digest.hexdigest() != expected:
        raise ValueError(f"Download hash mismatch for {path.name}")


def fetch(url: str, dest: Path) -> None:
    subprocess.run(["curl", "--fail", "--location", "--silent", "--show-error",
                    "--retry", "3", "--max-time", "180", "--output", str(dest), url], check=True)


def prepare(target: str, dest: Path) -> None:
    url, expected = ASSETS[target]
    with tempfile.TemporaryDirectory(dir=dest.parent) as tmp:
        stage = Path(tmp)
        artifact = stage / url.rsplit("/", 1)[1]
        fetch(url, artifact)
        verify_sha256(artifact, expected)

        if target.startswith("windows"):
            runtime = stage / "runtime"
            shutil.unpack_archive(artifact, runtime)
            (runtime / "mpv.exe").stat()
            build = SOURCE + "/ci"
        else:
            artifact.chmod(0o755)
            subprocess.run([str(artifact), "--appimage-extract"], cwd=stage,
                           stdout=subprocess.DEVNULL, check=True)
            runtime = (stage / "squashfs-root").resolve(strict=True)
            launcher = runtime / "mpv"
            launcher.write_text(
                '#!/bin/sh\nset -eu\nroot=$(CDPATH= cd -P -- "${0%/*}" && pwd)\n'
                'exec "$root/bin/mpv" "$@"\n',
                encoding="utf-8",
            )
            launcher.chmod(0o755)
            build = "https://github.com/pkgforge-dev/mpv-AppImage/tree/" + LINUX_TAG

        fetch(COPYRIGHT, runtime / "MPV-COPYRIGHT.txt")
        (runtime / "MPV-SOURCE.txt").write_text(
            f"mpv source: {SOURCE}\nBuild configuration: {build}\nUpstream binary: {url}\n",
            encoding="utf-8",
        )
        runtime.rename(dest)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--target", choices=ASSETS, required=True)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    output = args.output.resolve()
    if output.exists():
        parser.error(f"output already exists: {output}")
    output.parent.mkdir(parents=True, exist_ok=True)
    prepare(args.target, output)
