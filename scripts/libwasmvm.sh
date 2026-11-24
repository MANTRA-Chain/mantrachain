#!/bin/sh
# Extract and verify libwasmvm's static musl archive.
#
# The patched wasmvm is a private Go module, so the archive ships inside the
# module rather than on a public release page. Bump these sums with the module
# version in go.mod.
#
# usage: libwasmvm.sh [arch] [outdir]
set -eu

ARCH="${1:-$(uname -m)}"
case "$ARCH" in
  x86_64)  SUM=575c7b1f8f66e621975ccc7c5eb34ab53678b31fc10ca2385847ff56c242fd2f ;;
  aarch64) SUM=817ee8ed7e18fd06291a6e0537224ed3b1063e37b484c944299345a432073e6e ;;
  *) echo "unsupported arch: $ARCH" >&2; exit 1 ;;
esac

MODULE=$(go list -mod=readonly -m -f '{{.Dir}}' github.com/CosmWasm/wasmvm/v3)
OUT="${2:-/lib}/libwasmvm_muslc.$ARCH.a"

unxz -c "$MODULE/internal/api/libwasmvm_muslc.$ARCH.a.xz" > "$OUT"
echo "$SUM  $OUT" | sha256sum -c -
