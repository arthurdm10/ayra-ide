#!/usr/bin/env bash
# Runs the GDB integration tests and the headless driver tests against GDB 12-18, one container per major,
# so the engine's startup sequence is checked on every supported version.
# Every row runs even if an earlier one fails. Exits non-zero if any row
# failed, skipped a test, or got a GDB of the wrong major (image drift).
set -euo pipefail

CONTAINER=${CONTAINER:-podman}
APT='apt-get update && apt-get install -y gdb binutils nasm clang'
DNF='dnf install -y gdb binutils nasm clang'
APK='apk add gdb binutils nasm clang'
PACMAN='pacman -Sy --noconfirm gdb binutils nasm clang'
# Ubuntu 22.04 (the last common distro with GDB 12) ships NASM 2.15.05, whose
# objects have no line table for %include files under any GDB. Take NASM from
# Debian bookworm instead so the row tests GDB 12, not NASM 2.15.
APT_NASM216='apt-get update && apt-get install -y gdb binutils clang curl ca-certificates'
APT_NASM216+=' && curl -fsSL -o /tmp/nasm.deb https://deb.debian.org/debian/pool/main/n/nasm/nasm_2.16.01-1_amd64.deb'
APT_NASM216+=' && dpkg -i /tmp/nasm.deb'

# major|image|install command
ROWS=(
  "12|ubuntu:22.04|$APT_NASM216"
  "13|debian:bookworm|$APT"
  "14|alpine:3.19|$APK"
  "15|ubuntu:24.04|$APT"
  "16|debian:trixie|$APT"
  "17|fedora:42|$DNF"
  "18|archlinux:latest|$PACMAN"
)

cd "$(dirname "$0")/.."
mkdir -p build/gdb-matrix
CGO_ENABLED=0 go test -c -tags novulkan -o build/debug.test ./internal/debug
CGO_ENABLED=0 go test -c -tags novulkan -o build/headless.test ./internal/headless

summary=()
failed=0
for row in "${ROWS[@]}"; do
  IFS='|' read -r major image install <<<"$row"
  log="build/gdb-matrix/gdb-$major.log"
  echo "== GDB $major on $image (log: $log)"

  rc=0
  # The inner sh -c runs inside the container only.
  "$CONTAINER" run --rm --cap-add=SYS_PTRACE --security-opt seccomp=unconfined \
    -v "$PWD/build:/w:ro" -v "$PWD/internal/headless:/headless:ro" "$image" sh -c \
    "$install && gdb --version | head -1 && /w/debug.test -test.v -test.count=1 -test.run GDB && cd /headless && /w/headless.test -test.v -test.count=1" \
    >"$log" 2>&1 || rc=$?

  # The first dotted number on the banner is the GDB version in every distro's
  # format ("GNU gdb (Ubuntu 12.1-0ubuntu1) 12.1").
  version=$(grep -m1 '^GNU gdb' "$log" | grep -oE -m1 '[0-9]+\.[0-9]+(\.[0-9]+)?' | head -1 || true)
  version=${version:-?}

  if [[ ${version%%.*} != "$major" ]]; then
    result="FAIL (image drift)"
  elif grep -q -- '--- SKIP' "$log"; then
    result="FAIL (skipped tests)"
  elif ((rc != 0)); then
    result="FAIL (exit $rc)"
  else
    result=PASS
  fi
  [[ $result == PASS ]] || failed=1
  summary+=("$major | $image | $version | $result")
done

echo
printf '%s\n' "major | image | gdb version | result" "${summary[@]}"
exit "$failed"
