#!/bin/sh
# Install planectl from a GitHub release on Linux or macOS:
#
#   curl -fsSL https://raw.githubusercontent.com/CalebFenton/planectl/master/install.sh | sh
#
# PLANECTL_VERSION picks a release, such as v0.1.1 (default: the latest).
# PLANECTL_INSTALL_DIR picks the directory (default: ~/.local/bin).
#
# Everything runs inside main, so a download cut short runs nothing.
set -eu

main() {
	repo=CalebFenton/planectl
	dir=${PLANECTL_INSTALL_DIR:-$HOME/.local/bin}

	case $(uname -s) in
	Linux) os=linux ;;
	Darwin) os=darwin ;;
	*) fail "this script is for Linux and macOS; on Windows run install.ps1 (see the README)" ;;
	esac
	case $(uname -m) in
	x86_64 | amd64) arch=amd64 ;;
	arm64 | aarch64) arch=arm64 ;;
	*) fail "no release for $(uname -m); build from source: go install github.com/$repo@latest" ;;
	esac

	if [ -n "${PLANECTL_VERSION:-}" ]; then
		base=https://github.com/$repo/releases/download/$PLANECTL_VERSION
	else
		base=https://github.com/$repo/releases/latest/download
	fi
	archive=planectl_${os}_${arch}.tar.gz

	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT
	download "$base/$archive" "$tmp/$archive"
	download "$base/checksums.txt" "$tmp/checksums.txt"

	want=$(awk -v f="$archive" '$2 == f { print $1 }' "$tmp/checksums.txt")
	if command -v sha256sum >/dev/null 2>&1; then
		got=$(sha256sum "$tmp/$archive")
	else
		got=$(shasum -a 256 "$tmp/$archive")
	fi
	got=${got%% *}
	[ -n "$want" ] && [ "$got" = "$want" ] || fail "$archive does not match checksums.txt; nothing was installed"

	tar -xzf "$tmp/$archive" -C "$tmp" planectl
	mkdir -p "$dir"
	mv -f "$tmp/planectl" "$dir/planectl"
	chmod 755 "$dir/planectl"
	echo "Installed $("$dir/planectl" --version) to $dir/planectl"

	case :$PATH: in
	*:"$dir":*) ;;
	*) echo "$dir is not on your PATH. Add this line to your shell's startup file (~/.bashrc, ~/.zshrc):
  export PATH=\"$dir:\$PATH\"" ;;
	esac
	echo "Next: planectl auth login https://YOUR-PLANE-HOST/YOUR-WORKSPACE"
}

download() {
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --retry 3 -o "$2" "$1" || fail "could not download $1"
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$2" "$1" || fail "could not download $1"
	else
		fail "install curl or wget first"
	fi
}

fail() {
	echo "planectl install: $1" >&2
	exit 1
}

main "$@"
