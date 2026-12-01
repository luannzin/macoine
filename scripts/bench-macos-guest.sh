#!/usr/bin/env bash
# Quick A/B benchmark of a running macOS guest over SSH (no sudo in the guest).
#
#   scripts/bench-macos-guest.sh [user@host] [port]     (default $USER@127.0.0.1 2222)
#
# Needs Remote Login on in the guest and key login (ssh-copy-id -p PORT USER@HOST).
# Prints one line per test; run it before and after a change, same VM, same load.
set -euo pipefail
TARGET=${1:-$USER@127.0.0.1}
PORT=${2:-2222}
KEY=${MACOINE_VM_KEY:-$HOME/.ssh/macoine_vm}
ssh -i "$KEY" -p "$PORT" -o BatchMode=yes "$TARGET" 'bash -s' <<'EOF'
set -e
cd "$(mktemp -d)"
t() { local s=$(perl -MTime::HiRes=time -e 'print time'); "$@" >/dev/null 2>&1; perl -MTime::HiRes=time -e "printf '%.2f s', time-$s"; }
# What was measured: a result means little without the guest it came from.
echo "guest                   : macOS $(sw_vers -productVersion), $(sysctl -n hw.ncpu) CPUs, $(($(sysctl -n hw.memsize) >> 30)) GiB, disk on $(diskutil info / 2>/dev/null | sed -n 's/^ *Protocol: *//p' || true)"
echo "disk write 2 GiB + sync : $(t sh -c 'dd if=/dev/zero of=big bs=1m count=2048 && sync')"
echo "disk 5000 small files   : $(t sh -c 'mkdir f && for i in $(seq 5000); do echo $i > f/$i; done && sync && rm -rf f')"
# The 2 GiB file is in the guest's cache by now: these are CPU-bound.
echo "cpu sha256 2 GiB 1 core : $(t openssl dgst -sha256 big)"
echo "cpu sha256 2 GiB x ncpu : $(t sh -c 'for i in $(seq "$(sysctl -n hw.ncpu)"); do openssl dgst -sha256 big & done; wait')"
# 20 million reads at random offsets of 512 MiB: each one misses the TLB, so this
# is the test the size of the pages behind the guest's RAM moves.
echo "mem random reads 512 MiB: $(t perl -e '$s="\0" x (1<<29); $x=1; for(1..20_000_000){$x=($x*1103515245+12345)&0x7fffffff; $n+=ord(substr($s,$x%(1<<29),1))}')"
rm -f big
# Programming: a clean debug build of one Swift package at a fixed tag, the
# compiler's work on every CPU. Needs the Command Line Tools (or Xcode); the
# checkout stays in ~/Library/Caches so the network is out of the timing.
if xcrun --find swift >/dev/null 2>&1; then
  pkg=~/Library/Caches/macoine-bench/swift-argument-parser
  [ -d "$pkg" ] || git -c advice.detachedHead=false clone -q --depth 1 --branch 1.5.0 https://github.com/apple/swift-argument-parser "$pkg"
  rm -rf "$pkg/.build"
  echo "swift build, clean      : $(t sh -c "cd '$pkg' && xcrun swift build -c debug")"
  rm -rf "$pkg/.build"
else
  echo "swift build, clean      : skipped (no Command Line Tools: xcode-select --install)"
fi
cd /; rm -rf "$OLDPWD"
EOF
