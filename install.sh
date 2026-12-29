#!/bin/sh
# Installs or updates taskdeck from this folder: builds it into ~/.local/bin (keeping a dated
# backup of the old one), teaches agents its commands, restarts the terminal home if it is
# running, and, when Orca is installed, adds taskdeck to Orca and loads its plugin. Safe to run
# again after a git pull. Options: --no-orca skips the Orca steps. TASKDECK_BIN_DIR installs
# somewhere else (and then leaves the running home alone).
set -eu

repo=$(cd "$(dirname "$0")" && pwd)
bin_dir="${TASKDECK_BIN_DIR:-$HOME/.local/bin}"
with_orca=yes
for argument in "$@"; do
	case "$argument" in
	--no-orca) with_orca=no ;;
	-h | --help)
		printf 'usage: %s [--no-orca]\n' "$0"
		exit 0
		;;
	*)
		printf 'unknown option: %s\n' "$argument" >&2
		exit 2
		;;
	esac
done

say() { printf '\033[1m==>\033[0m %s\n' "$*"; }
warn() { printf '\033[33m!!\033[0m %s\n' "$*" >&2; }

missing=""
for tool in go git tmux claude; do
	command -v "$tool" >/dev/null 2>&1 || missing="$missing $tool"
done
if [ -n "$missing" ]; then
	warn "missing:$missing"
	warn "install Go, git and tmux with: brew install go git tmux"
	warn "install Claude Code from https://docs.claude.com/en/docs/claude-code, then run this again"
	exit 1
fi
command -v nvim >/dev/null 2>&1 || warn "Neovim not found: everything works except walkthroughs (brew install neovim)"

say "building taskdeck"
mkdir -p "$bin_dir"
target="$bin_dir/taskdeck"
(cd "$repo" && go build -o "$target.new" .)
if [ -f "$target" ]; then
	cp -p "$target" "$target.backup-$(date +%m-%d-%y)"
fi
mv "$target.new" "$target"
say "installed $target"
case ":$PATH:" in
*":$bin_dir:"*) ;;
*) warn "$bin_dir is not on your PATH; add this line to ~/.zshrc: export PATH=\"$bin_dir:\$PATH\"" ;;
esac

say "teaching agents the taskdeck commands"
"$target" skill install

say "checking"
"$target" doctor || warn "doctor found the problems above"

if [ -z "${TASKDECK_BIN_DIR:-}" ] && tmux -L taskdeck has-session -t =taskdeck 2>/dev/null; then
	tmux -L taskdeck respawn-pane -k -t =taskdeck:home 2>/dev/null && say "restarted the terminal home on the new version"
fi

orca_cli=""
if [ "$with_orca" = yes ]; then
	if command -v orca >/dev/null 2>&1; then
		orca_cli=orca
	elif [ -x /Applications/Orca.app/Contents/Resources/bin/orca ]; then
		orca_cli=/Applications/Orca.app/Contents/Resources/bin/orca
	fi
fi
if [ -n "$orca_cli" ]; then
	say "setting up Orca"
	if "$target" orca setup; then
		"$orca_cli" plugin dev load "$repo/orca-plugin" || true
		say "if Orca printed an approval line above, run it to turn the plugin on"
	else
		warn "start Orca, then run: taskdeck orca setup && orca plugin dev load $repo/orca-plugin"
	fi
fi

say "done: run taskdeck in any terminal, or press ⌘⇧H in Orca"
