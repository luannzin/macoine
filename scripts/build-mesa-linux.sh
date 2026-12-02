#!/usr/bin/env bash
# Builds Mesa's radeonsi VA-API driver (video decode and processing) for the VM alone, with the
# libdrm it needs, into $DATA/mesa/VERSION: no root, nothing of the system's Mesa replaced.
#
#   scripts/build-mesa-linux.sh          about 5 minutes; sources in .build/mesa
#
# Why: reims-vgpu lands a video's reference pictures in the guest's surfaces by the driver's
# video processing only where its import check passes, and radeonsi 26.0.8 (Ubuntu 26.04) fails
# it for NV12 and P010 (a sample of 0x07 comes out 0x14). Each reference frame of the lock
# screen's 4K HEVC video was then read back and copied by the CPU. 26.2.8 passes the check.
#
# mesa/current points at it, and macoine start and the macOS entry give it to the VM through
# three variables (videoEnv in host.go): LD_LIBRARY_PATH puts this libdrm in QEMU's process
# before the system's RADV loads its own (one libdrm_amdgpu a process: RADV and the VA driver
# share its GPU device). AMD GPUs only. Without the build the VM takes the system's driver.
set -euo pipefail
MESA=26.2.8
MESA_KEY=57551DE15B968F6341C248F68D8E31AFC32428A6   # Eric Engestrom, who signed 26.2.8
LIBDRM=2.4.134
LIBDRM_KEY=34FF9526CFEF0E97A340E2E40FDE7BE0E88F5E48 # Simon Ser
ROOT=$(cd "$(dirname "$0")/.." && pwd)
B=$ROOT/.build/mesa
DATA=${MACOINE_DATA:-${XDG_DATA_HOME:-$HOME/.local/share}/macoine}
P=$DATA/mesa/$MESA
mkdir -p "$B"
cd "$B"
export GNUPGHOME=$B/gnupg
mkdir -p -m 700 "$GNUPGHOME"

# fetch URL KEY: the tarball, checked against its signature by KEY.
fetch() {
  local f=${1##*/}
  [[ -f $f ]] || curl -fsSLO "$1"
  [[ -f $f.sig ]] || curl -fsSLO "$1.sig"
  gpg --list-keys "$2" >/dev/null 2>&1 ||
    curl -fsSL "https://keys.openpgp.org/vks/v1/by-fingerprint/$2" | gpg --quiet --import
  gpg --quiet --verify "$f.sig" "$f"
  [[ -d ${f%.tar.xz} ]] || tar xf "$f"
}
fetch "https://archive.mesa3d.org/mesa-$MESA.tar.xz" "$MESA_KEY"
fetch "https://dri.freedesktop.org/libdrm/libdrm-$LIBDRM.tar.xz" "$LIBDRM_KEY"

# Meson and Mako, in a venv of their own.
[[ -x venv/bin/meson ]] || { python3 -m venv venv && venv/bin/pip install -q meson mako pyyaml packaging; }
export PATH=$B/venv/bin:$PATH

# libva's and libelf's headers, without installing their -dev packages: their libraries stay the
# system's (libva loads the driver; the driver links the system's libelf.so.1).
SYS=$B/sysroot/usr/lib/x86_64-linux-gnu
if [[ ! -f $SYS/pkgconfig/libelf.pc ]]; then
  apt-get download libva-dev libelf-dev
  for d in libva-dev_*.deb libelf-dev_*.deb; do dpkg -x "$d" sysroot; done
  sed -i -e "s|^prefix=.*|prefix=$B/sysroot/usr|" -e 's|^libdir=/usr/lib/x86_64-linux-gnu|libdir=${prefix}/lib/x86_64-linux-gnu|' \
    -e 's|^Requires.private: zlib libzstd|Requires.private: zlib|' "$SYS"/pkgconfig/*.pc
  ln -sf /usr/lib/x86_64-linux-gnu/libelf.so.1 "$SYS/libelf.so"
fi
export PKG_CONFIG_PATH=$P/lib/pkgconfig:$SYS/pkgconfig

[[ -d build-drm ]] || meson setup build-drm "libdrm-$LIBDRM" --prefix="$P" --libdir=lib --buildtype=release \
  -Damdgpu=enabled -Dradeon=disabled -Dintel=disabled -Dnouveau=disabled -Dvmwgfx=disabled \
  -Dfreedreno=disabled -Dvc4=disabled -Detnaviv=disabled -Dexynos=disabled -Domap=disabled \
  -Dtegra=disabled -Dcairo-tests=disabled -Dman-pages=disabled -Dvalgrind=disabled -Dtests=false
ninja -C build-drm install

# radeonsi on ACO alone (no LLVM), VA-API only: no OpenGL, EGL, GBM or Vulkan.
[[ -d build ]] || meson setup build "mesa-$MESA" --prefix="$P" --libdir=lib --buildtype=release -Db_ndebug=true \
  -Dgallium-drivers=radeonsi -Dvulkan-drivers= -Dgallium-va=enabled -Dvideo-codecs=all \
  -Dplatforms= -Dglx=disabled -Degl=disabled -Dgbm=disabled -Dopengl=false -Dgles1=disabled -Dgles2=disabled \
  -Dllvm=disabled -Damd-use-llvm=false -Dc_link_args="-Wl,-rpath,$P/lib" -Dcpp_link_args="-Wl,-rpath,$P/lib"
ninja -C build install
ln -sfn "$MESA" "$DATA/mesa/current"

echo "Mesa $MESA's VA driver is in $P (mesa/current): macoine start and the macOS entry give it to the VM."
