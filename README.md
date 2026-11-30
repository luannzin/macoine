# macoine

macOS on a Linux PC as if it were a second OS: a **macOS** entry in the boot menu starts a Linux
that does nothing but run a macOS VM, tuned for it and full screen on every screen. Your Linux
entry stays as it was.

The VM is [reims-vgpu](https://github.com/steelbrain/reims-vgpu)'s: x86-64 macOS (Tahoe 26, the
last x86 macOS) under KVM, with Metal on your GPU's Vulkan driver. macoine builds its runtime with
a few patches of its own (`patches/`) and drives its `reims-ctl`.

## Needs

- x86-64 with VT-x/AMD-V, a Vulkan GPU driver, Linux 7.2 or later for the macOS entry (Ubuntu
  26.04: `sudo apt install linux-oem-26.04b`; 6.13 to 7.1 run in a slower small-page mode).
- A stable TSC: `macoine doctor` says so, and how to fix it if not.
- Build packages (Ubuntu/Debian), as upstream's `scripts/install-ctl.sh` lists them, plus Go:

  ```sh
  sudo apt-get install build-essential git curl pkg-config python3 python3-venv ninja-build flex \
    bison bzip2 cmake clang lld libglib2.0-dev libpixman-1-dev libslirp-dev zlib1g-dev libfdt-dev \
    libpipewire-0.3-dev libpulse-dev libasound2-dev libusb-1.0-0-dev libspice-server-dev \
    libgnutls28-dev liburing-dev libvulkan1 vulkan-tools libx11-dev libxext-dev libxrandr-dev \
    libxcursor-dev libxi-dev libxfixes-dev libxss-dev libxtst-dev libxkbcommon-dev libwayland-dev \
    libwayland-bin libdecor-0-dev libegl-dev libgl-dev libdrm-dev libgbm-dev libdbus-1-dev \
    libudev-dev libgtk-3-dev golang-1.26-go
  ```

## Build

```sh
scripts/build-runtime-linux.sh                 # runtime: about 10 minutes the first time
PATH=/usr/lib/go-1.26/bin:$PATH go build       # ./macoine
```

## Use

```sh
./macoine doctor                               # the host, then reims-ctl's own checks
./macoine ctl create mac --macos tahoe --start # a VM; or just ./macoine for reims-ctl's interface
```

Install macOS in the VM's window: Disk Utility, View → Show All Devices, erase the ~137 GB
**QEMU NVMe Ctrl Media** as APFS (GUID), then Reinstall macOS. Afterwards
`./macoine ctl eject mac`.

## The macOS entry

```sh
sudo apt install sway passt brightnessctl
./macoine mode install     # one sudo prompt: "macOS (macoine)" joins the boot menu
./macoine mode boot        # restart into macOS once (or pick it in the menu)
./macoine mode status
./macoine mode remove      # one sudo prompt: the boot menu is Linux's alone again
```

The entry boots the same kernel into a Linux that runs nothing but the VM:

- **RAM**: all but 6 GiB of it goes to macOS, on 1 GiB pages set aside at boot (`hugepages=`),
  so the guest's memory costs one TLB entry a GiB and starts with no huge-page merging.
- **CPU**: every core but the first two is taken away from Linux's scheduler (`isolcpus`,
  `nohz_full`, `rcu_nocbs`) and each vCPU is pinned to one of their threads; Linux, QEMU's GPU
  and disk threads keep the first two cores. macOS sees those cores as they are (6 cores of 2
  threads here), and the CPUs run on the performance governor.
- **GPU**: no desktop, no compositing: sway shows macOS's displays full screen, one per screen
  (display *i* on screen *i*), and the GPU runs at its top clocks.
- **Network**: passt over vhost-user instead of QEMU's built-in SLIRP.
- The VM's RAM never goes to swap or zram, and its CPU time comes first.
- Shutting macOS down powers the PC off. **Ctrl+Alt+Shift+Backspace** restarts it, into Linux.

Why not 100% of the machine: the GPU work (Metal translated to Vulkan, presenting frames) runs on
the host's CPU and memory, beside the vCPUs. The first two cores keep that work off the vCPUs, so
frames don't wait on macOS's own load, and the 6 GiB keep the GPU memory an iGPU takes out of RAM
from running out. `macoine mode status`, run in the entry, shows what Linux actually uses; the
margin can shrink once that is measured.

## Keys

The PC keyboard reaches macOS by position: **Super (Windows key) is ⌘ Command**, Alt is ⌥
Option, Ctrl is Control. To have ⌘ next to the space bar as on a Mac, swap them in macOS: System
Settings → Keyboard → Keyboard Shortcuts → Modifier Keys → Option ↔ Command. Fn itself never
leaves the keyboard (the laptop handles it), and the Globe key has no PC equivalent; the laptop's
Fn+volume and Fn+brightness keys work the speakers and the screen. macOS's keyboard layout should
match the physical one (Brazilian ABNT2, for example).

Linux's own entry is untouched and stays the default; the menu shows for 5 seconds. `install`
writes three files (`/etc/grub.d/42_macoine`, `/etc/systemd/system/macoine.target`,
`/etc/systemd/system/macoine-session.service`), sets the VM's RAM, vCPUs and borderless windows
through `reims-ctl set`, and copies `macoine` to `~/.local/bin`; `remove` deletes the three files.
The VM runs in the entry only: its RAM there is more than a desktop session leaves free.

## Speed

- The disk: `./macoine ctl set mac --disk-controller virtio` (after `eject`) puts it on virtio-blk
  with its own iothread, TRIM, io_uring and no second copy in the host's page cache.
- `scripts/bench-macos-guest.sh` times disk and CPU in the guest over SSH (Remote Login on, key
  login), for before/after comparisons.

## Limits

- x86 macOS runs Intel and universal apps only: Apple-silicon-only apps say "not supported on this
  Mac". Tahoe is the last x86 macOS.
- No Docker Desktop or VMs inside macOS on an AMD host (macOS's hypervisor needs Intel's VMX).
- GPU speed is your GPU's, through a Metal-to-Vulkan translation: fine for the desktop, apps and
  Safari testing, not a measure of a real Mac's GPU.

## License

Apache-2.0 ([`LICENSE`](LICENSE)); the patches carry their targets' licenses
([`patches/LICENSE`](patches/LICENSE)).
