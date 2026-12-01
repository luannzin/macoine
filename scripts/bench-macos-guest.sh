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
echo "disk write 2 GiB + sync : $(t sh -c 'dd if=/dev/zero of=big bs=1m count=2048 && sync')"
echo "disk 5000 small files   : $(t sh -c 'mkdir f && for i in $(seq 5000); do echo $i > f/$i; done && sync && rm -rf f')"
# The 2 GiB file is in the guest's cache by now: these are CPU-bound.
echo "cpu sha256 2 GiB 1 core : $(t openssl dgst -sha256 big)"
echo "cpu sha256 2 GiB x ncpu : $(t sh -c 'for i in $(seq "$(sysctl -n hw.ncpu)"); do openssl dgst -sha256 big & done; wait')"
rm -f big; cd /; rm -rf "$OLDPWD"
EOF
