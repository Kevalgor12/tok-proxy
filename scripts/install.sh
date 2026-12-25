#!/bin/sh
# tok installer for macOS / Linux.
#   curl -fsSL https://raw.githubusercontent.com/Kevalgor12/tok-proxy/main/scripts/install.sh | sh
# Downloads the standalone tok binary (no Node required), puts it on PATH, installs hooks.
set -e

# The last line of this file calls main, so a script that arrives incomplete does nothing.
main() {
  # Override with TOK_REPO=owner/repo to install from a fork.
  REPO="${TOK_REPO:-Kevalgor12/tok-proxy}"

  OS=$(uname -s)
  ARCH=$(uname -m)
  case "$OS" in
    Linux)  os=linux ;;
    Darwin) os=macos ;;
    *) echo "Unsupported OS: $OS" >&2; exit 1 ;;
  esac
  case "$ARCH" in
    x86_64|amd64)  arch=x64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) echo "Unsupported architecture: $ARCH" >&2; exit 1 ;;
  esac

  URL="https://github.com/$REPO/releases/latest/download/tok-$os-$arch"
  DIR="$HOME/.local/bin"
  DEST="$DIR/tok"

  # A tok that is already there stays until the new one is complete and runs.
  mkdir -p "$DIR"
  NEW=$(mktemp "$DIR/.tok-new.XXXXXX")
  trap 'rm -f "$NEW"' EXIT
  trap 'exit 1' HUP INT TERM
  echo "Downloading $URL ..."
  curl -fsSL "$URL" -o "$NEW"
  chmod 755 "$NEW"

  # macOS: drop any quarantine flag and ad-hoc sign so Gatekeeper lets it run.
  # Apple Silicon won't launch an unsigned binary, so the signature is required, not optional.
  if [ "$os" = "macos" ]; then
    xattr -d com.apple.quarantine "$NEW" 2>/dev/null || true
    codesign --force --sign - "$NEW" 2>/dev/null || true
  fi

  if ! "$NEW" --version >/dev/null 2>&1; then
    echo "The downloaded file does not run on this computer. Nothing was installed." >&2
    exit 1
  fi
  mv -f "$NEW" "$DEST"

  # Nudge PATH if needed.
  case ":$PATH:" in
    *":$DIR:"*) ;;
    *)
      case "$SHELL" in
        */zsh) profile='~/.zshrc' ;;
        *)     profile='~/.profile' ;;
      esac
      echo "Add $DIR to your PATH, e.g.:"
      echo "  echo 'export PATH=\"\$HOME/.local/bin:\$PATH\"' >> $profile"
      ;;
  esac

  # Set tok up in the AI tools it finds.
  if "$DEST" init; then
    echo ""
    echo "tok installed to $DEST"
    echo "Restart your AI tool, then run:  tok doctor"
  else
    echo ""
    echo "tok installed to $DEST, but it could not be set up everywhere, see above."
    echo "Correct that, then run:  tok init"
    exit 1
  fi
}

main
