#!/bin/sh
# Install a Slopp release binary (Linux/macOS).
# The .sha256 asset detects corrupt downloads; it is not a signature.
# Env: SLOPP_VERSION (default latest; accepts 0.3.0-draft or v0.3.0-draft),
#      SLOPP_INSTALL_DIR (default ~/.local/bin),
#      SLOPP_BASE_URL (override download base, for local/mirror testing).
set -eu

main() {
  repo="${SLOPP_REPO:-waifutech/slopp-lang}"
  version="${SLOPP_VERSION:-latest}"
  os_raw="$(uname -s)"
  case "$os_raw" in
    Linux) os="linux" ;;
    Darwin) os="macos" ;;
    *) echo "slopp: unsupported OS: $os_raw (Linux and macOS use this script; Windows: download the zip asset)" >&2; exit 1 ;;
  esac
  arch="$(uname -m)"
  if [ "$os_raw" = "Darwin" ] && [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || true)" = "1" ]; then
    arch="arm64"
  fi
  case "$arch" in
    x86_64|amd64) arch="x86_64" ;;
    arm64|aarch64) arch="arm64" ;;
    *) echo "slopp: unsupported architecture: $arch" >&2; exit 1 ;;
  esac
  case "$os-$arch" in
    linux-x86_64|linux-arm64|macos-x86_64|macos-arm64) ;;
    *) echo "slopp: no release binary for $os-$arch" >&2; exit 1 ;;
  esac

  if [ "$version" != "latest" ]; then
    case "$version" in
      v*) ;;
      *) version="v$version" ;;
    esac
  fi
  if [ -n "${SLOPP_BASE_URL:-}" ]; then
    base="$SLOPP_BASE_URL"
  elif [ "$version" = "latest" ]; then
    base="https://github.com/$repo/releases/latest/download"
  else
    base="https://github.com/$repo/releases/download/$version"
  fi
  asset="slopp-$os-$arch.tar.gz"

  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT
  trap 'exit 1' HUP INT TERM

  fetch() {
    if command -v curl >/dev/null 2>&1; then
      curl -fsSL "$1" -o "$2"
    elif command -v wget >/dev/null 2>&1; then
      wget -qO "$2" "$1"
    else
      echo "slopp: need curl or wget to download" >&2
      exit 1
    fi
  }

  echo "Downloading $asset..."
  fetch "$base/$asset" "$tmp/$asset"
  fetch "$base/$asset.sha256" "$tmp/$asset.sha256"

  if command -v sha256sum >/dev/null 2>&1; then
    (cd "$tmp" && sha256sum -c "$asset.sha256") >/dev/null
  elif command -v shasum >/dev/null 2>&1; then
    (cd "$tmp" && shasum -a 256 -c "$asset.sha256") >/dev/null
  else
    echo "slopp: need sha256sum or shasum to verify the download" >&2
    exit 1
  fi

  tar -xzf "$tmp/$asset" -C "$tmp"
  install_dir="${SLOPP_INSTALL_DIR:-$HOME/.local/bin}"
  mkdir -p "$install_dir"
  if command -v install >/dev/null 2>&1; then
    install -m 0755 "$tmp/slopp" "$install_dir/slopp"
  else
    cp "$tmp/slopp" "$install_dir/slopp"
    chmod 0755 "$install_dir/slopp"
  fi
  echo "Installed $("$install_dir/slopp" --version) to $install_dir/slopp"
  case ":$PATH:" in
    *":$install_dir:"*) ;;
    *) echo "Add $install_dir to PATH to run 'slopp' by name." ;;
  esac
}

main "$@"
