#!/usr/bin/env bash
# Bootstrap a checkout on Debian/Ubuntu or use the installed macOS toolchain.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local CGO_ENABLED=1 GIT_TERMINAL_PROMPT=0
export GIT_ALLOW_PROTOCOL=https:file
version=$(awk '$1=="go" {print $2}' go.mod)
tools="$PWD/.tools"
export GOBIN="$tools/bin"
mkdir -p "$GOBIN"
scratch=$(mktemp -d "$tools/bootstrap.XXXXXXXX")
trap 'rm -rf -- "$scratch"' EXIT
export PATH="$GOBIN:$tools/go$version/bin:$PATH"

if [[ $(uname -s) == Linux ]]; then
  missing=0
  for tool in make git cc python3 curl tar gzip diff sha256sum; do
    command -v "$tool" >/dev/null || missing=1
  done
  if (( missing )) || [[ ! -s /etc/ssl/certs/ca-certificates.crt || ! -f /usr/include/stdlib.h ]]; then
    if (( EUID != 0 )) || ! command -v apt-get >/dev/null; then
      echo "Install build-essential, git, python3, curl, ca-certificates, tar, gzip and diffutils first" >&2
      exit 1
    fi
    export DEBIAN_FRONTEND=noninteractive
    apt-get update
    apt-get install -y --no-install-recommends build-essential git python3 curl ca-certificates tar gzip diffutils
  fi
  if [[ $(go env GOVERSION 2>/dev/null || true) != "go$version" ]]; then
    case "$version/$(uname -m)" in
      1.27.5/x86_64) arch=amd64; sum=174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91 ;;
      1.27.5/aarch64) arch=arm64; sum=6646f0fca41f88090aef3ebbfc2b93a80b33c329f16f8a140302809eea0ebbdb ;;
      *) echo "Install Go $version for $(uname -m) first" >&2; exit 1 ;;
    esac
    curl --fail --silent --show-error --retry 3 "https://dl.google.com/go/go$version.linux-$arch.tar.gz" -o "$scratch/go.tgz"
    echo "$sum  $scratch/go.tgz" | sha256sum --check -
    tar -xzf "$scratch/go.tgz" -C "$scratch"
    [[ ! -e "$tools/go$version" ]] || { echo "Inspect invalid $tools/go$version" >&2; exit 1; }
    mv "$scratch/go" "$tools/go$version"
    hash -r
  fi
fi
[[ $(go env GOVERSION) == "go$version" ]] || { echo "Go $version required" >&2; exit 1; }
go version
for tool in git make python3 cc; do command -v "$tool"; done
install_tool() {
  local binary=$1 module=$2 release=$3
  if [[ ! -x "$GOBIN/$binary" ]] || ! go version -m "$GOBIN/$binary" | awk -v v="$release" -v g="go$version" '
    NR==1 {compiler=($NF==g)} $1=="mod" {matched=($3==v)} END {exit !(compiler && matched)}'; then
    go install "$module@$release"
  fi
}
install_tool golangci-lint github.com/golangci/golangci-lint/v2/cmd/golangci-lint v2.16.0
install_tool govulncheck golang.org/x/vuln/cmd/govulncheck v1.11.0
make --no-print-directory -s modules | while IFS= read -r module; do
  (cd "$module" && go mod download && go mod tidy -diff && go mod verify)
done
# Compare regenerated contracts without overwriting any work.
out="$scratch/schemas"
mkdir "$out"
go run ./internal/schemagen "$out"
diff -ru schemas "$out"
