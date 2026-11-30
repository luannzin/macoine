#!/usr/bin/env bash
# Builds macoine's runtime: reims-ctl, reims-util and QEMU with reims-vgpu's
# library linked in, from pinned upstream commits plus patches/series.txt, and
# installs it as macoine's current runtime.
#
#   scripts/build-runtime-linux.sh
#
# Sources and builds go to .build/ (which .gitignore leaves out); the runtime
# goes to $MACOINE_DATA/runtimes/<id> (default ~/.local/share/macoine), <id>
# being the upstream short commit and a hash of the patch set, and
# runtimes/current points at it.
#
# Needs the build packages of upstream's scripts/install-ctl.sh (its apt_pkgs,
# see README.md), rustup, and network access for the first run. Runs again
# incrementally.
set -euo pipefail

REIMS_VGPU_REV=3731afd9b13416a24f74ec27a90b3913aef2dcc0

ROOT=$(cd "$(dirname "$0")/.." && pwd)
WORK=$ROOT/.build
DATA=${MACOINE_DATA:-${XDG_DATA_HOME:-$HOME/.local/share}/macoine}
SRC=$WORK/src/reims-vgpu
UTIL=$WORK/src/reims-util
BUILD=$WORK/build
say() { printf '==> %s\n' "$*"; }

# 1. Sources at the pinned commits. A checkout at another commit is reset
#    first: the patch queue below applies again.
mkdir -p "$WORK/src"
[[ -d $SRC/.git ]] || git clone --depth 1 https://github.com/steelbrain/reims-vgpu "$SRC"
# The tree is reset every run and the queue applied fresh below: patches may
# touch each other's lines, which an "already applied?" check misreads.
git -C "$SRC" submodule foreach --quiet 'git reset -q --hard'
git -C "$SRC" reset -q --hard
if [[ $(git -C "$SRC" rev-parse HEAD) != "$REIMS_VGPU_REV" ]]; then
  say "reims-vgpu: moving to $REIMS_VGPU_REV"
  git -C "$SRC" fetch --depth 1 origin "$REIMS_VGPU_REV"
  git -C "$SRC" checkout -q "$REIMS_VGPU_REV"
fi
git -C "$SRC" submodule update --init --depth 1 vendor/qemu
UTIL_REV=$(sed -n 's/^pub const REV: &str = "\([0-9a-f]*\)";/\1/p' "$SRC/crates/reims-ctl/src/reims_util.rs")
[[ -n $UTIL_REV ]] || { echo "could not read reims-util's commit from reims_util.rs" >&2; exit 1; }
[[ -d $UTIL/.git ]] || git clone https://github.com/steelbrain/reims-util "$UTIL"
git -C "$UTIL" checkout -q "$UTIL_REV" 2>/dev/null ||
  { git -C "$UTIL" fetch -q origin "$UTIL_REV" && git -C "$UTIL" checkout -q "$UTIL_REV"; }

# 2. Patch queue, in order; a conflict stops the build.
PATCH_FILES=()
while read -r target file _; do
  [[ -z ${target:-} || $target == \#* ]] && continue
  case $target in
    reims-vgpu) dir=$SRC ;;
    vendor/qemu) dir=$SRC/vendor/qemu ;;
    *) echo "unknown patch target: $target" >&2; exit 1 ;;
  esac
  patch=$ROOT/patches/$file
  git -C "$dir" apply "$patch"
  say "patch $file: applied"
  PATCH_FILES+=("$patch")
done <"$ROOT/patches/series.txt"

# 3. The library, QEMU on it, reims-ctl and reims-util.
TOOLCHAIN=$(sed -n 's/^channel = "\(.*\)"/\1/p' "$SRC/rust-toolchain.toml")
say "library (cargo xtask dist)"
make -C "$SRC"
say "QEMU"
PC=$SRC/target/dist-vulkan/lib/pkgconfig
QEMU_REV=$(git -C "$SRC/vendor/qemu" rev-parse HEAD)
if [[ ! -f $BUILD/qemu/build.ninja || "$(cat "$BUILD/qemu/qemu-source" 2>/dev/null)" != "$QEMU_REV" ]] ||
  ! cmp -s "$PC/reims-vgpu.pc" "$BUILD/qemu/reims-vgpu.pc.configured"; then
  rm -rf "$BUILD/qemu"
  mkdir -p "$BUILD/qemu"
  # Upstream's Linux options (install-ctl.sh), x86-64 guests alone, plus
  # virtio-9p for shared folders.
  (cd "$BUILD/qemu" && PKG_CONFIG_PATH=$PC "$SRC/vendor/qemu/configure" --prefix=/qemu \
    --target-list=x86_64-softmmu --enable-kvm --disable-sdl --enable-gtk --enable-slirp \
    --enable-libusb --enable-spice --enable-gnutls --enable-virtfs --enable-reims-vgpu \
    --disable-docs --disable-tests --disable-werror)
  cp "$PC/reims-vgpu.pc" "$BUILD/qemu/reims-vgpu.pc.configured"
  echo "$QEMU_REV" >"$BUILD/qemu/qemu-source"
fi
ninja -C "$BUILD/qemu"
rm -rf "$BUILD/qemu-stage"
DESTDIR=$BUILD/qemu-stage ninja -C "$BUILD/qemu" install >/dev/null
say "reims-ctl"
(cd "$SRC/crates/reims-ctl" && cargo build --release)
say "reims-util"
(cd "$UTIL" && cargo "+$TOOLCHAIN" build --release)

# 4. Install as runtimes/<id> and point runtimes/current at it. The id names
#    the patch set too, so a new build installs beside the one a running VM
#    may still use.
# ponytail: the binaries link this host's system libraries (glib, pixman,
# slirp, spice, gtk, ...), so the runtime runs on this distro release alone.
# Another distro builds its own; a shared build bundles them under lib/ with
# an $ORIGIN rpath, leaving glibc, libvulkan.so.1 and the GPU drivers to the host.
ID="${REIMS_VGPU_REV:0:7}-$(cat "${PATCH_FILES[@]}" | sha256sum | cut -c1-6)"
DEST=$DATA/runtimes/$ID
rm -rf "$DEST.tmp"
mkdir -p "$DEST.tmp/bin" "$DEST.tmp/qemu/bin"
cp "$SRC/crates/reims-ctl/target/release/reims-ctl" "$UTIL/target/release/reims-util" "$DEST.tmp/bin/"
cp "$BUILD/qemu-stage/qemu/bin/qemu-system-x86_64" "$BUILD/qemu-stage/qemu/bin/qemu-img" \
  "$SRC/target/dist-vulkan/bin/reims-vgpu-compile" "$DEST.tmp/qemu/bin/"
cp -r "$BUILD/qemu-stage/qemu/share" "$DEST.tmp/qemu/"
cat >"$DEST.tmp/PROVENANCE" <<EOF
reims-vgpu    $REIMS_VGPU_REV https://github.com/steelbrain/reims-vgpu
vendor/qemu   $QEMU_REV
metal2vulkan  $(sed -n 's/^metal2vulkan = .*rev = "\([0-9a-f]*\)".*/\1/p' "$SRC/Cargo.toml" | head -1)
reims-util    $UTIL_REV
patches       $(basename -a "${PATCH_FILES[@]}" | tr '\n' ' ')
built         $(date -u +%Y-%m-%dT%H:%M:%SZ)
EOF
rm -rf "$DEST"
mv "$DEST.tmp" "$DEST"
ln -sfn "$ID" "$DATA/runtimes/current"
say "runtime $ID installed in $DEST (runtimes/current)"
