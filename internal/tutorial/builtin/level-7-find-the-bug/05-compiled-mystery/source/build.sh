#!/bin/sh
# Rebuilds gas/mystery from mystery.s, or writes it to the path given as $1.
# Run it with sh.
#
# Built with GNU as and ld 2.47 (binutils). The bytes do not depend on the
# folder or the time, so these versions always give SHA-256
# 83307aedf6f8605ceddae66e221095d0f512544cec3174830952c9f142a61536
set -eu
here=$(dirname "$0")
out=${1:-$here/../gas/mystery}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

as --64 -o "$tmp/mystery.o" "$here/mystery.s"
ld -m elf_x86_64 -static -s --build-id=none -z noseparate-code -o "$out" "$tmp/mystery.o"
sha256sum "$out"
