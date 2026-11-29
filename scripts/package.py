#!/usr/bin/env python3
"""Package a clean source tree or build a per-platform client release."""
import argparse
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
DIST = ROOT / "dist"
SOURCE_FILES = (
    ".gitignore", "LICENSE", "README.md", "go.mod", "install.ps1",
    "install.sh", "scripts/package.py", "scripts/prepare_mpv.py", ".github/workflows/build.yml",
    "internal/account/bridge.py", "internal/account/test_bridge.py", "internal/account/requirements.txt",
    "internal/desktop/session.ps1",
)


def source_archive(stage: Path) -> Path:
    inputs = [ROOT / name for name in SOURCE_FILES]
    if (ROOT / "go.sum").is_file():
        inputs.append(ROOT / "go.sum")
    for folder in ("cmd", "internal"):
        inputs.extend(sorted((ROOT / folder).rglob("*.go")))
    target = stage / "music_player-source.zip"
    with zipfile.ZipFile(target, "w", zipfile.ZIP_DEFLATED) as archive:
        for entry in inputs:
            if entry.is_symlink() or not entry.resolve().is_relative_to(ROOT):
                raise ValueError(f"Source entry is a link outside the packaging allowlist: {entry}")
            archive.write(entry, Path("music_player") / entry.relative_to(ROOT))
    return target


def client_archive(stage: Path, target: str, mpv_bundle: Path | None) -> Path:
    system, arch = target.split("-")
    name = "music_player-" + target
    package = stage / name
    package.mkdir()
    binary = "music_player.exe" if system == "windows" else "music_player"
    env = dict(os.environ, CGO_ENABLED="0", GOOS=system, GOARCH=arch)
    subprocess.run(["go", "build", "-buildvcs=false", "-trimpath", "-o", str(package / binary),
                    "./cmd/music_player"], check=True, cwd=ROOT, env=env)
    installer = "install.ps1" if system == "windows" else "install.sh"
    for rel in (installer, "LICENSE", "README.md", "internal/account/requirements.txt"):
        dest = package / rel
        dest.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(ROOT / rel, dest)
    if mpv_bundle is not None:
        bundle = mpv_bundle.resolve(strict=True)
        mpv = bundle / ("mpv.exe" if system == "windows" else "mpv")
        if not mpv.is_file():
            raise ValueError(f"Expected {mpv} in the mpv runtime bundle")
        if system == "linux" and not os.access(mpv, os.X_OK):
            raise ValueError(f"Linux mpv must be executable: {mpv}")
        for path in bundle.rglob("*"):
            if path.is_symlink() and (Path(os.readlink(path)).is_absolute()
                                      or not path.resolve(strict=True).is_relative_to(bundle)):
                raise ValueError(f"Runtime symlink must point inside the bundle: {path}")
        if system == "windows":
            for item in bundle.iterdir():
                dest = package / item.name
                if dest.exists():
                    raise ValueError(f"mpv runtime would overwrite a player file: {item.name}")
                if item.is_dir():
                    shutil.copytree(item, dest)
                else:
                    shutil.copy2(item, dest)
        else:
            shutil.copytree(bundle, package / "mpv-runtime", symlinks=True)
    if system == "linux":
        # Web-uploaded repository files can lose the executable bit.
        (package / installer).chmod(0o755)
    if system == "windows":
        result = stage / (name + ".zip")
        with zipfile.ZipFile(result, "w", zipfile.ZIP_DEFLATED) as archive:
            for file in sorted(package.rglob("*")):
                if file.is_file():
                    archive.write(file, file.relative_to(stage))
    else:
        result = stage / (name + ".tar.gz")

        def owner(info):
            info.uid = info.gid = 0
            info.uname = info.gname = ""
            return info

        with tarfile.open(result, "w:gz") as archive:
            archive.add(package, name, filter=owner)
    return result


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    group = parser.add_mutually_exclusive_group(required=True)
    group.add_argument("--source", action="store_true")
    group.add_argument("--target", choices=("windows-amd64", "linux-amd64", "linux-arm64", "windows-arm64"))
    parser.add_argument("--mpv-bundle", type=Path, help="complete runtime directory for the selected target")
    parser.add_argument("--output-dir", type=Path, default=DIST)
    args = parser.parse_args()
    if args.source and args.mpv_bundle:
        parser.error("--mpv-bundle requires --target")
    args.output_dir.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=args.output_dir) as temp:
        stage = Path(temp)
        result = source_archive(stage) if args.source else client_archive(stage, args.target, args.mpv_bundle)
        final = args.output_dir / result.name
        result.replace(final)
        print(final)
