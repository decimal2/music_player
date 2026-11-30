#!/bin/sh
# Install a checkout or an extracted Linux release for the current user.
set -eu
[ "$(uname -s)" = Linux ] || { echo "Run install.ps1 on Windows." >&2; exit 1; }
root=$(CDPATH='' cd -P -- "$(dirname -- "$0")" && pwd)
bindir=$HOME/.local/bin
venv=${XDG_DATA_HOME:-$HOME/.local/share}/music_player/venv
mkdir -p "$bindir"
stage=$(mktemp "$bindir/.music_player.XXXXXXXX")
trap 'rm -f "$stage"' EXIT
trap 'exit 1' HUP INT TERM
bundled_mpv=$root/mpv-runtime/mpv

if [ -f "$root/go.mod" ]; then
    command -v go >/dev/null || { echo "Install Go 1.22+ to build a checkout, or download a Linux release." >&2; exit 1; }
    (cd "$root" && go build -buildvcs=false -trimpath -o "$stage" ./cmd/music_player)
elif [ -f "$root/music_player" ]; then
    if [ -x "$bundled_mpv" ] || [ -d "$root/python-runtime" ]; then
        rm -- "$stage"
        ln -s -- "$root/music_player" "$stage"
    else
        cp -- "$root/music_player" "$stage"
    fi
else
    echo "Run this installer from a complete checkout or extracted release." >&2
    exit 1
fi
[ -L "$stage" ] || chmod 755 "$stage"
"$stage" -help >/dev/null 2>&1 || { echo "The executable cannot run on this machine. Use a matching release or build the checkout." >&2; exit 1; }

if [ -d "$root/python-runtime" ]; then
    "$root/python-runtime/bin/python3" -I -B -c 'from qqmusic_api import Client, Credential' || {
        echo "The bundled Python runtime is incomplete. Extract the complete release again." >&2; exit 1; }
elif [ -n "${MUSIC_PLAYER_PYTHON:-}" ]; then
    "$MUSIC_PLAYER_PYTHON" -c 'from importlib.metadata import version; assert version("qqmusic-api-python") == "0.9.0"; import qqmusic_api' || {
        echo "Use a configured MUSIC_PLAYER_PYTHON or unset it to install the private Python environment." >&2; exit 1; }
else
    if [ ! -x "$venv/bin/python" ]; then
        python3 -c 'import sys; sys.exit(sys.version_info < (3, 10))' || {
            echo "Install Python 3.10+ and python3-venv, then rerun this installer." >&2; exit 1; }
        python3 -m venv "$venv" || { echo "Install your distribution's python3-venv package and retry." >&2; exit 1; }
    fi
    "$venv/bin/python" -m pip install --disable-pip-version-check -r "$root/internal/account/requirements.txt"
fi

mv -f -- "$stage" "$bindir/music_player"

# .profile covers POSIX login shells. Interactive Bash/Zsh can start without it.
ensure_path() {
    rc=$1
    line=$2
    if ! grep -Fqx -- "$line" "$rc" 2>/dev/null; then
        mkdir -p -- "$(dirname -- "$rc")"
        printf '\n%s\n' "$line" >> "$rc"
    fi
}
line='case ":$PATH:" in *":$HOME/.local/bin:"*) ;; *) export PATH="$HOME/.local/bin:$PATH" ;; esac'
ensure_path "$HOME/.profile" "$line"
login_shell=${SHELL:-sh}
case "${login_shell##*/}" in
    bash)
        ensure_path "$HOME/.bashrc" "$line"
        for rc in "$HOME/.bash_profile" "$HOME/.bash_login"; do
            if [ -e "$rc" ]; then ensure_path "$rc" "$line"; break; fi
        done
        ;;
    zsh) ensure_path "${ZDOTDIR:-$HOME}/.zshrc" "$line" ;;
    fish) ensure_path "${XDG_CONFIG_HOME:-$HOME/.config}/fish/conf.d/music_player.fish" 'fish_add_path -g "$HOME/.local/bin"' ;;
esac
printf 'Installed %s\n' "$bindir/music_player"
if [ ! -L "$bindir/music_player" ] && ! command -v mpv >/dev/null; then
    echo "For audio, install mpv with your distribution (Ubuntu/Debian: sudo apt install mpv)."
fi
case ":$PATH:" in
    *":$bindir:"*) echo "Run music_player." ;;
    *) echo 'Open a new terminal, or run: export PATH="$HOME/.local/bin:$PATH"';;
esac
