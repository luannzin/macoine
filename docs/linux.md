# macoine on Linux

macoine runs macOS VMs on Linux with [reims-vgpu](https://github.com/steelbrain/reims-vgpu)'s
virtual GPU (Metal on your GPU's Vulkan driver), under KVM.

## Host

- x86-64 with VT-x/AMD-V, `/dev/kvm` and `/dev/udmabuf` usable by you (a desktop session usually
  grants both; otherwise join the `kvm` group).
- A Vulkan GPU driver (Mesa RADV/ANV or NVIDIA's).
- Linux 7.2 or later puts guest RAM on huge pages. **Linux 6.13 to 7.1 runs in small-page mode**
  (guest RAM on 4 KiB pages, a bit slower) when every
  `/sys/kernel/mm/transparent_hugepage/*shmem_enabled` is `never` or `deny`, which is Ubuntu's
  default. That is what makes Ubuntu 26.04's 7.0 work: see `patches/README.md`.

## Build

Packages (Ubuntu/Debian), as upstream's `scripts/install-ctl.sh` lists them, plus Go and WebKitGTK:

```sh
sudo apt-get install build-essential git curl pkg-config python3 python3-venv ninja-build flex bison \
  bzip2 cmake clang lld libglib2.0-dev libpixman-1-dev libslirp-dev zlib1g-dev libfdt-dev \
  libpipewire-0.3-dev libpulse-dev libasound2-dev libusb-1.0-0-dev libspice-server-dev \
  libgnutls28-dev libvulkan1 vulkan-tools libx11-dev libxext-dev libxrandr-dev libxcursor-dev \
  libxi-dev libxfixes-dev libxss-dev libxtst-dev libxkbcommon-dev libwayland-dev libwayland-bin \
  libdecor-0-dev libegl-dev libgl-dev libdrm-dev libgbm-dev libdbus-1-dev libudev-dev \
  libgtk-3-dev libwebkit2gtk-4.1-dev golang-1.26-go
```

Runtime (reims-ctl, reims-util, QEMU with the library; about 10 minutes the first time):

```sh
scripts/build-runtime-linux.sh      # -> runtime/out/reims-runtime-linux-x64-<id>.tar.zst
```

App:

```sh
(cd frontend && pnpm install && pnpm build)
PATH=/usr/lib/go-1.26/bin:$PATH go build -tags desktop,production,webkit2_41 -o build/bin/macoine .
```

## Use

```sh
build/bin/macoine runtime install runtime/out/reims-runtime-linux-x64-<id>.tar.zst
build/bin/macoine doctor                     # host checks, then reims-ctl's
build/bin/macoine vm create --macos tahoe --cpus 6 --memory 8G tahoe
build/bin/macoine vm start tahoe
build/bin/macoine                            # the window
```

`REIMS_GO_DATA_ROOT` picks the data folder (VMs, runtimes, downloads).
