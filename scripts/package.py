#!/usr/bin/env python3
"""Package a clean source tree or build a per-platform client release."""
import argparse
import os
from pathlib import Path
import re
import shutil
import subprocess
import tarfile
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
DIST = ROOT / "dist"
SOURCE_FILES = (
    ".gitignore", "LICENSE", "README.md", "go.mod", "install.ps1",
    "install.sh", "scripts/package.py", "scripts/prepare_mpv.py", "scripts/prepare_python.py", "scripts/test_package.py",
    ".github/workflows/build.yml",
    "internal/account/bridge.py", "internal/account/test_bridge.py", "internal/account/test_stream_worker.py",
    "internal/account/requirements.txt",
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


def validate_links(bundle: Path) -> None:
    for path in bundle.rglob("*"):
        if path.is_symlink() and (Path(os.readlink(path)).is_absolute()
                                  or not path.resolve(strict=True).is_relative_to(bundle)):
            raise ValueError(f"Runtime symlink must point inside the bundle: {path}")


def client_archive(stage: Path, target: str, mpv_bundle: Path, python_bundle: Path,
                   version: str, commit: str) -> Path:
    system, arch = target.split("-")
    name = "music_player-" + target
    mpv_bundle = mpv_bundle.resolve()
    python_bundle = python_bundle.resolve()
    mpv = mpv_bundle / ("mpv.exe" if system == "windows" else "mpv")
    python = python_bundle / ("python.exe" if system == "windows" else "bin/python3")
    for executable, prepare in ((mpv, "prepare_mpv.py"), (python, "prepare_python.py")):
        if not executable.is_file() or (system == "linux" and not os.access(executable, os.X_OK)):
            raise ValueError(f"Missing runtime executable {executable}. Run scripts/{prepare} first.")
    sites = (python_bundle / "Lib/site-packages",) if system == "windows" else python_bundle.glob("lib/python*/site-packages")
    if not any((site / "qqmusic_api/__init__.py").is_file() and
               (site / "qqmusic_api_python-0.9.0.dist-info/METADATA").is_file() for site in sites):
        raise ValueError("Missing QQ Music SDK 0.9.0 in the Python runtime. Run scripts/prepare_python.py first.")
    validate_links(mpv_bundle)
    validate_links(python_bundle)
    package = stage / name
    package.mkdir()
    binary = "music_player.exe" if system == "windows" else "music_player"
    env = dict(os.environ, CGO_ENABLED="0", GOOS=system, GOARCH=arch)
    if not all(re.fullmatch(r"[\w.+-]+", value, re.ASCII) for value in (version, commit)):
        raise ValueError("Invalid build version or commit")
    ldflags = f"-X main.version={version} -X main.commit={commit}"
    subprocess.run(["go", "build", "-buildvcs=false", "-trimpath", "-ldflags", ldflags, "-o", str(package / binary),
                    "./cmd/music_player"], check=True, cwd=ROOT, env=env)
    installer = "install.ps1" if system == "windows" else "install.sh"
    for rel in (installer, "LICENSE", "README.md", "internal/account/requirements.txt"):
        dest = package / rel
        dest.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(ROOT / rel, dest)
    if system == "windows":
        for item in mpv_bundle.iterdir():
            dest = package / item.name
            if dest.exists():
                raise ValueError(f"mpv runtime would overwrite a player file: {item.name}")
            if item.is_dir():
                shutil.copytree(item, dest)
            else:
                shutil.copy2(item, dest)
    else:
        shutil.copytree(mpv_bundle, package / "mpv-runtime", symlinks=True)
    shutil.copytree(python_bundle, package / "python-runtime", symlinks=True)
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

        with tarfile.open(result, "w:gz", compresslevel=6) as archive:
            archive.add(package, name, filter=owner)
    return result


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    group = parser.add_mutually_exclusive_group(required=True)
    group.add_argument("--source", action="store_true")
    group.add_argument("--target", choices=("windows-amd64", "linux-amd64", "linux-arm64", "windows-arm64"))
    parser.add_argument("--mpv-bundle", type=Path, help="complete runtime directory for the selected target")
    parser.add_argument("--python-bundle", type=Path, help="relocatable Python runtime with the QQ Music SDK")
    parser.add_argument("--version-label", default=(os.environ.get("GITHUB_REF_NAME")
                        if os.environ.get("GITHUB_REF_TYPE") == "tag" else "dev"))
    parser.add_argument("--commit", default=os.environ.get("GITHUB_SHA", "unknown")[:12])
    parser.add_argument("--output-dir", type=Path, default=DIST)
    args = parser.parse_args()
    if args.source and (args.mpv_bundle or args.python_bundle):
        parser.error("runtime bundles require --target")
    args.output_dir = args.output_dir.resolve()
    args.output_dir.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=args.output_dir) as temp:
        stage = Path(temp)
        try:
            result = source_archive(stage) if args.source else client_archive(
                stage, args.target, args.mpv_bundle or DIST / "mpv-runtime", args.python_bundle or DIST / "python-runtime",
                args.version_label, args.commit)
        except ValueError as err:
            parser.error(str(err))
        final = args.output_dir / result.name
        result.replace(final)
        print(final)
