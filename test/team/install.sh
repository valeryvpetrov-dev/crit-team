#!/bin/sh
# Test source installation with an isolated home, no Make and a competing CDPATH.
set -eu
CDPATH= cd -P "$(dirname "$0")/../.."
work=$(mktemp -d)
work=$(CDPATH= cd -P "$work" && pwd)
trap 'rm -rf "$work"' EXIT
trap 'exit 1' HUP INT TERM
ln -s "$PWD" "$work/source"
mkdir -p "$work/other/source" "$work/bin" "$work/home" "$work/other/scripts"
for tool in sh go dirname mkdir mktemp install mv rm; do
    ln -s "$(command -v "$tool")" "$work/bin/$tool"
done
cache=$(go env GOCACHE)
modules=$(go env GOMODCACHE)
cd "$work"
export HOME="$work/home"
unset CLAUDE_CONFIG_DIR
if sh source/install.sh unsupported; then exit 1; fi
test ! -e "$HOME/.local/bin/crit-team"
CDPATH="$work/other" PATH="$work/bin" GOCACHE="$cache" GOMODCACHE="$modules" sh source/install.sh codex
team="$HOME/.local/bin/crit-team"
"$team" setup codex --check
"$team" setup claude
"$team" setup claude --check
cmp "$HOME/.agents/skills/crit-team/SKILL.md" "$HOME/.claude/skills/crit-team/SKILL.md"
"$team" setup claude --remove
test ! -e "$HOME/.claude/skills/crit-team/SKILL.md"
"$work/home/.local/bin/crit-team" --version | grep -E '^crit [0-9.]+-team[.][0-9]+$'
test ! -e "$work/other/dist"
