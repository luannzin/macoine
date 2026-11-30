#!/usr/bin/env bash
# Builds macoine's Linux x86-64 runtime: reims-ctl, reims-util and QEMU with
# reims-vgpu's library linked in, from pinned upstream commits plus the patch
# queue in patches/series-linux.txt, and packs it in the layout
# internal/runtime installs (docs/portable-runtime-spec.md §2.1, without .exe).
#
#   scripts/build-runtime-linux.sh
#
# Sources and builds go to runtime/ (which .gitignore leaves out); the output
# is runtime/out/reims-runtime-linux-x64-<id>.tar.zst and its .sha256
# sidecar, <id> being the upstream short commit, "-linux-" and a hash of the
# patch set. Install it with
# `macoine runtime install <archive>`.
#
# Needs the build packages of upstream's scripts/install-ctl.sh (its apt_pkgs),
# rustup, and network access for the first run. Runs again incrementally.
set -euo pipefail

REIMS_VGPU_REV=3731afd9b13416a24f74ec27a90b3913aef2dcc0

ROOT=$(cd "$(dirname "$0")/.." && pwd)
WORK=$ROOT/runtime
OUT=$WORK/out
SRC=$WORK/src/reims-vgpu
UTIL=$WORK/src/reims-util
BUILD=$WORK/build
say() { printf '==> %s\n' "$*"; }
sha() { sha256sum "$1" | cut -d' ' -f1; }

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
PATCHES_JSON=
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
  PATCHES_JSON+="${PATCHES_JSON:+,}
    {\"name\": \"$file\", \"target\": \"$target\", \"sha256\": \"$(sha "$patch")\"}"
done <"$ROOT/patches/series-linux.txt"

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

# 4. Stage and pack. The id names the patch set too, so a new queue installs
#    beside the old runtime instead of over it (a running VM may use that one).
# ponytail: the binaries link this host's system libraries (glib, pixman,
# slirp, spice, gtk, ...), so the archive runs on this distro release alone.
# A portable build bundles them under lib/ with an $ORIGIN rpath, leaving
# glibc, libvulkan.so.1 and the GPU driver stack to the host.
ID="${REIMS_VGPU_REV:0:7}-linux-$(cat "${PATCH_FILES[@]}" | sha256sum | cut -c1-6)"
NAME=reims-runtime-$ID
STAGE=$BUILD/stage/$NAME
rm -rf "$BUILD/stage"
mkdir -p "$STAGE/bin" "$STAGE/qemu/bin" "$STAGE/patches" "$STAGE/licenses/qemu"
cp "$SRC/crates/reims-ctl/target/release/reims-ctl" "$UTIL/target/release/reims-util" "$STAGE/bin/"
cp "$BUILD/qemu-stage/qemu/bin/qemu-system-x86_64" "$BUILD/qemu-stage/qemu/bin/qemu-img" "$STAGE/qemu/bin/"
cp "$SRC/target/dist-vulkan/bin/reims-vgpu-compile" "$STAGE/qemu/bin/"
cp -r "$BUILD/qemu-stage/qemu/share" "$STAGE/qemu/"
cp "${PATCH_FILES[@]}" "$STAGE/patches/"
cp "$ROOT/NOTICE.md" "$STAGE/"
cp -r "$SRC/LICENSE" "$SRC/LICENSES" "$STAGE/licenses/"
cp "$SRC/vendor/qemu/COPYING" "$SRC/vendor/qemu/COPYING.LIB" "$STAGE/licenses/qemu/"

FILES=(bin/reims-ctl bin/reims-util qemu/bin/qemu-system-x86_64 qemu/bin/qemu-img qemu/bin/reims-vgpu-compile)
SHA_JSON=
for f in "${FILES[@]}"; do
  SHA_JSON+="${SHA_JSON:+,}
    \"$f\": \"$(sha "$STAGE/$f")\""
done
QEMU_VERSION=$("$STAGE/qemu/bin/qemu-system-x86_64" --version | head -1)
METAL_REV=$(sed -n 's/^metal2vulkan = .*rev = "\([0-9a-f]*\)".*/\1/p' "$SRC/Cargo.toml" | head -1)
cat >"$STAGE/manifest.json" <<EOF
{
  "schema_version": 2,
  "name": "$NAME",
  "platform": "linux-x86_64",
  "upstream_repo": "https://github.com/steelbrain/reims-vgpu",
  "commit": "$ID",
  "full_commit": "$REIMS_VGPU_REV",
  "qemu_version": "$QEMU_VERSION",
  "util_version": "$UTIL_REV",
  "built_at": "$(date -u +%Y-%m-%dT%H:%M:%SZ)",
  "file_count": $(find "$STAGE" -type f | wc -l),
  "raw_bytes": $(du -sb "$STAGE" | cut -f1),
  "sha256": {$SHA_JSON
  },
  "vendor_qemu_commit": "$QEMU_REV",
  "util_commit": "$UTIL_REV",
  "metal2vulkan_commit": "$METAL_REV",
  "patches": [$PATCHES_JSON
  ],
  "channel": "alpha",
  "kind": "reims-vgpu",
  "runtime_api": "1.0.0",
  "license": "GPL-2.0-or-later OR LGPL-3.0-or-later; QEMU GPL-2.0",
  "origin": "official"
}
EOF

mkdir -p "$OUT"
ARCHIVE=$OUT/reims-runtime-linux-x64-$ID.tar.zst
tar -C "$BUILD/stage" --zstd -cf "$ARCHIVE" "$NAME"
(cd "$OUT" && sha256sum "$(basename "$ARCHIVE")" >"$(basename "$ARCHIVE").sha256")
say "$ARCHIVE ($(du -h "$ARCHIVE" | cut -f1))"
