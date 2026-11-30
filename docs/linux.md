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

## macOS restarts "because of a problem" as it boots

If the host's kernel marks its TSC unstable at boot (`journalctl -k | grep -i tsc` shows
"Marking TSC unstable", and the clocksource is `hpet`), KVM can't keep the VM's CPUs in step and
macOS panics half a second into every boot with "Non-monotonic time". On laptops with an invariant
TSC (`constant_tsc nonstop_tsc` in `/proc/cpuinfo`) this is usually the clocksource watchdog
misreading the HPET early in boot, so it comes and goes between boots. `macoine doctor` shows it,
and `vm start` refuses until it is fixed: add `tsc=nowatchdog` to `GRUB_CMDLINE_LINUX_DEFAULT` in
`/etc/default/grub`, run `sudo update-grub` and restart Linux.

## Speed

With the VM stopped:

- **Huge pages**: boot Linux 7.2 or later (on Ubuntu 26.04, `sudo apt install linux-oem-26.04b`
  gives Canonical's signed 7.3). Nothing else to set: `doctor` drops "small-page mode".
- **CPUs and RAM**: `macoine vm set --cpus 12 --memory 16G <vm>` on an 8-core/16-thread host leaves
  the host 4 threads for the GPU work QEMU does for the guest. Guest RAM is allocated in full when
  the VM starts, so give it what it needs, not all you have.
- **Disk**: `macoine vm set --disk-controller virtio <vm>` (after `macoine vm eject <vm>`) moves
  the system disk to virtio-blk on its own I/O thread with TRIM, faster than NVMe in Reims-Go's
  measurements (patches/README.md).
  On Linux that disk also skips the host's page cache (O_DIRECT) and runs on io_uring: macOS
  caches its own disk, so a second copy in the host's cache only eats the host's RAM.
- Automatic at every start: the VM's RAM is kept out of swap and zram, and its CPU time comes
  before the host's other apps (`MemorySwapMax=0`, `CPUWeight=1000` on the systemd scope QEMU
  runs in).
- A fresh install indexes for a while (Spotlight, Photos): apps open faster once it is done.
- `scripts/bench-macos-guest.sh` times disk and CPU in the guest over SSH (Remote Login on, key
  login), for before/after comparisons.

## Displays

- `macoine vm set --displays 2 --borderless true <vm>`: macOS gets two displays, each full screen
  on its own host screen (display *i* on screen *i*), like a Mac with two monitors.
- Without `--borderless`, each display is a window. On Wayland the compositor places windows, not
  the app, so they all open on one screen: drag one to the other screen (GNOME: Super+Shift+→).
- Arrange the two displays as they sit on your desk in macOS's System Settings → Displays.

The same settings are in the window's VM settings (Compute, Display, Storage).
