#!/bin/sh
# Install from an extracted Team release or a trusted source checkout.
set -eu
if [ "$#" -gt 1 ] || { [ "$#" -eq 1 ] && [ "$1" != codex ] && [ "$1" != claude ]; }; then
    echo "Usage: sh install.sh [codex|claude]" >&2
    exit 2
fi
CDPATH= cd -P "$(dirname "$0")"
if [ -f ./crit-team ] && [ ! -f ./Makefile ]; then
    source_path=./crit-team
elif [ -f ./Makefile ] && [ -f ./go.mod ]; then
    sh scripts/build-team.sh
    source_path=./dist/crit-team
else
    echo "Extract the full Crit Team archive before installing." >&2
    exit 1
fi
bin="${HOME:?Set HOME}/.local/bin"
mkdir -p "$bin"
if [ -d "$bin/crit-team" ] || [ -L "$bin/crit-team" ]; then
    echo "Choose a regular file for $bin/crit-team. Existing directory or link left intact." >&2
    exit 1
fi
# Older releases have no update command. Let the candidate migrate their
# installation before replacing anything, including optional agent skills.
if [ -f "$bin/crit-team" ]; then
    exec "$source_path" install-update "$@"
fi
tmp=$(mktemp "$bin/.crit-team.XXXXXX")
trap 'rm -f "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
install -m 755 "$source_path" "$tmp"
# Check the OS, architecture and binary before replacing a working version.
"$tmp" --version
mv -f "$tmp" "$bin/crit-team"
printf 'Installed %s/crit-team\n' "$bin"
case ":${PATH:-}:" in
    *:"$bin":*) ;;
    *) echo 'For this shell, run export PATH="$HOME/.local/bin:$PATH"' ;;
esac
if [ "$#" -eq 1 ]; then
    "$bin/crit-team" setup "$1"
fi
printf 'Try %s/crit-team demo\n' "$bin"
