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
./macoine start mac                            # on this desktop: 60% of the RAM, all but 4 CPUs
```

Install macOS in the VM's window: Disk Utility, View → Show All Devices, erase the ~137 GB
**QEMU NVMe Ctrl Media** as APFS (GUID), then Reinstall macOS. Afterwards
`./macoine ctl eject mac`. In Setup Assistant, answer Screen Time with **Set Up Later**: its
Continue spun forever here, at every login, until that pane was done.

Then set macOS up for the VM, over SSH: turn on Remote Login in macOS (System Settings → General
→ Sharing), and from Linux:

```sh
ssh-keygen -t ed25519 -N '' -f ~/.ssh/macoine_vm      # once
ssh-copy-id -i ~/.ssh/macoine_vm -p 2222 USER@127.0.0.1
scripts/tune-macos-guest.sh USER@127.0.0.1             # USER: macOS's short account name
```

It turns off idle sleep, standby and Power Nap (the VM has no ACPI S3: idle sleep only reaches a
dark wake) and automatic installs of macOS updates: reims-vgpu's guest drivers support the
releases upstream has tested, so update once it does. macOS's look stays as Apple ships it;
Reduce Transparency and Reduce Motion (Accessibility → Display) take blur and animation work off
a weak GPU, at the cost of that look.

`macoine start` sizes the VM for a desktop each time, undoing the macOS entry's settings, which
need the entry's 1 GiB pages and isolated CPUs; `macoine ctl start` starts it as last set.

## The macOS entry

```sh
sudo apt install sway passt brightnessctl
./macoine mode install     # one sudo prompt: "macOS (macoine)" joins the boot menu
./macoine mode boot        # restart into macOS once, through the desktop's Restart (or pick it in the menu)
./macoine mode status
./macoine mode remove      # one sudo prompt: the boot menu is Linux's alone again
```

The entry boots the same kernel into a Linux that runs nothing but the VM:

- **RAM**: all but 4 GiB of it goes to macOS, on 1 GiB pages set aside at boot (`hugepages=`),
  so the guest's memory costs one TLB entry a GiB and starts with no huge-page merging. The
  entry drops Linux's `crashkernel=` (kdump's reserve, 512 MiB here), so Linux keeps about
  5.3 GiB; QEMU takes about 0.2 GiB beside the guest's RAM, and an iGPU's own carve-out (4 GiB
  here) holds most of the guest's GPU memory.
- **CPU**: every core but the first two is taken away from Linux's scheduler (`isolcpus`,
  `nohz_full`, `rcu_nocbs`), devices' interrupts stay off them (`irqaffinity`), and each vCPU is
  pinned to one of their threads; Linux, QEMU's GPU and disk threads keep the first two cores.
  macOS sees those cores as they are (6 cores of 2 threads here), and the CPUs run on the
  performance governor.
- **Nothing else runs**: for that boot alone (`systemd.mask=` on its command line) no timers
  (package upgrades, fstrim, indexing), snapd, Docker, systemd-oomd (which would kill the VM
  under memory pressure) or power daemon (auto-cpufreq, power-profiles-daemon, TLP: they would
  undo the performance governor). They are back at the next Linux boot.
- **GPU**: no desktop, no compositing: sway shows macOS's displays full screen, one per screen
  (display *i* on screen *i*, the built-in one first), and the GPU runs its full-screen 3D power
  profile. The entry counts the screens sway has as it starts, waiting up to 5 s for every
  screen it has seen (`~/.config/macoine/screens`: an HDMI screen can come up seconds after sway
  does, and one unplugged since costs those 5 s); a screen plugged in later needs the next boot.
- If sway can't start (twice here it found the GPU still taken as the boot splash quit), the
  session tries again, and after 5 failures in a minute restarts the PC, into Linux. If
  OpenCore halts (once here it failed to read its own first driver, from a disk that read fine
  before and after), the entry resets the VM, up to 3 times.
- **Network**: passt instead of QEMU's built-in SLIRP: 3.2–3.4 Gbit/s host to guest here.
- The VM's RAM never goes to swap or zram, its CPU time comes first, and the OOM killer takes
  other processes before it.
- Shutting macOS down powers the PC off. **Ctrl+Alt+Shift+Backspace** restarts it, into Linux.

Why not 100% of the machine: the GPU work (Metal translated to Vulkan, presenting frames) runs on
the host's CPU and memory, beside the vCPUs. The first two cores keep that work off the vCPUs, so
frames don't wait on macOS's own load. `macoine mode status`, run in the entry, shows what Linux
actually has left.

Measured and left out, on this laptop (Ryzen 7 5700U, a 15 W-class APU whose CPU and GPU share
one power budget):

- `-overcommit cpu-pm=on` (the guest's idle halts the CPU with no VM exit): the package drew
  12.1 W against 7.75 W with 6 idle vCPUs, about 0.7 W a vCPU, which the busy cores' boost
  would lose. KVM's halt polling covers short idles instead.
- The GPU held at its top clocks (`power_dpm_force_performance_level=high`), for the same power
  budget; the 3D profile raises clocks quickly under load and still lowers them idle.
- AVIC (interrupts with no VM exit): macOS runs x2APIC under KVM, which Zen 2's AVIC can't
  accelerate, and KVM turns its IPI half off on Zen 2 for erratum 1235.
- A raw disk image instead of qcow2: reads matched (2 GiB uncached in 2.6–2.9 s), writes were no
  faster.
- passt over vhost-user: passt 2026-01-20 (Ubuntu 26.04's) dies as QEMU connects
  (`Failed to add fd to epoll`); its socket is fast enough.

## Keys

The PC keyboard reaches macOS by position: **Super (Windows key) is ⌘ Command**, Alt is ⌥
Option, Ctrl is Control. To have ⌘ next to the space bar as on a Mac, swap them in macOS: System
Settings → Keyboard → Keyboard Shortcuts → Modifier Keys → Option ↔ Command. Fn itself never
leaves the keyboard (the laptop handles it), and the Globe key has no PC equivalent; the laptop's
Fn+volume and Fn+brightness keys work the speakers and the screen. macOS's keyboard layout should
match the physical one (Brazilian ABNT2, for example).

Linux's own entry is untouched and stays the default; the menu shows for 5 seconds. `install`
writes three files (`/etc/grub.d/42_macoine`, `/etc/systemd/system/macoine.target`,
`/etc/systemd/system/macoine-session.service`) and copies `macoine` to `~/.local/bin` (run again,
it refreshes the copy and `~/.config/macoine/sway.conf`, and asks for sudo only where the three
files would change); `remove` deletes the three files. The entry sets the VM's RAM, vCPUs, topology and borderless windows as
it starts it; `macoine start` sets a desktop's back.

## Speed

- The disk: `./macoine ctl set mac --disk-controller virtio` (after `eject`) puts it on virtio-blk
  with its own iothread, TRIM, io_uring and no second copy in the host's page cache. Its writes
  go as fast as the host's SSD takes them (here 215 MB/s in the guest against 133–196 MB/s
  written directly on the host: a DRAM-less SSD 90% full has little fast cache left). Free space
  on the host's SSD speeds the guest's writes up.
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
