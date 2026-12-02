<p align="center">
  <picture>
    <source media="(prefers-reduced-motion: reduce)" srcset="assets/banner.png">
    <img src="assets/banner.webp" alt="macoine: macOS on your Linux PC" width="100%">
  </picture>
</p>

<p align="center">
  <a href="#install"><b>Install</b></a> ·
  <a href="#use">Use</a> ·
  <a href="#the-macos-entry">The macOS entry</a> ·
  <a href="#speed">Speed</a> ·
  <a href="#how-it-works">How it works</a>
</p>

macoine puts macOS on a Linux PC as if it were a second OS. The boot menu gets a **macOS** entry,
and picking it starts a Linux that does nothing but run a macOS VM, tuned for it and full screen on
every screen. Your Linux entry stays as it was, and the same VM also runs in a window on your Linux
desktop.

The VM is [reims-vgpu](https://github.com/steelbrain/reims-vgpu)'s: x86-64 macOS (Tahoe 26, the
last x86 macOS) under KVM, with Metal on your GPU's Vulkan driver. macoine builds its runtime with
a few patches of its own (`patches/`), drives its `reims-ctl`, and adds what goes around it: the
boot entry, the host's tuning, and scripts that measure each change.

From nothing to macOS, in order:

1. [Install](#install): the packages, the runtime and `macoine`, then `./macoine doctor`. The
   runtime takes about 10 minutes to build the first time.
2. [Use](#use): create the VM (macOS comes from Apple, about 18 GB), install macOS in it, and set
   macOS up for the VM over SSH.
3. [The macOS entry](#the-macos-entry): add it to the boot menu and restart into it.

## Install

What it needs:

- x86-64 with VT-x/AMD-V, a Vulkan GPU driver, Linux 7.2 or later for the macOS entry (Ubuntu
  26.04: `sudo apt install linux-oem-26.04b`; 6.13 to 7.1 run in a slower small-page mode).
- A stable TSC: `macoine doctor` says so, and how to fix it if not.
- [rustup](https://rustup.rs): reims-vgpu pins its Rust toolchain, and rustup fetches it.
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

Then build it:

```sh
git clone https://github.com/luannzin/macoine && cd macoine
scripts/build-runtime-linux.sh                 # runtime: about 10 minutes the first time
scripts/build-mesa-linux.sh                    # AMD GPUs with Mesa before 26.2: the VM's video driver
PATH=/usr/lib/go-1.26/bin:$PATH go build       # ./macoine
./macoine doctor                               # the host, then reims-ctl's own checks
```

The runtime is reims-ctl, reims-util and QEMU with reims-vgpu's library in it, built from a pinned
commit with `patches/` applied. It goes to `~/.local/share/macoine/runtimes/` (`$MACOINE_DATA`
moves it), beside the VMs. It links this distro's own libraries, so another distro builds its own.
Run the script again after a pull: it builds only what changed.

## Use

```sh
./macoine ctl create mac --macos tahoe --ssh-port 2222 --start   # a VM, its SSH on 127.0.0.1:2222
./macoine                                      # or reims-ctl's interface, to make one there
./macoine start mac                            # on this desktop: 60% of the RAM, all but 4 CPUs
```

Install macOS in the VM's window: Disk Utility, View → Show All Devices, erase the ~137 GB
disk as APFS (GUID), then Reinstall macOS. On the default SATA controller all three disks are
named **QEMU HARDDISK**: erase the ~137 GB one only. The 128 MiB one is OpenCore's, attached
writable: erased, the VM no longer boots and the Mac's identity (serial, MLB, UUID, ROM), which
reims-ctl keeps nowhere else, goes with it; the 2.7 GB one is the installer. Afterwards
`./macoine ctl eject mac`. In Setup Assistant, answer Screen Time with **Set Up Later**: its
Continue spun forever here, at every login, until that pane was done.

Then set macOS up for the VM, over SSH: turn on Remote Login in macOS (System Settings → General
→ Sharing), and from Linux (a VM made without `--ssh-port` has no port on the host:
`./macoine ctl set mac --ssh-port 2222` gives it one at its next start):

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

With `--no-spotlight` before the address it also turns Spotlight's indexing off on every volume:
Spotlight and Finder's search then find only what was indexed before (`sudo mdutil -a -i on` in
macOS turns it back on).

`macoine start` sizes the VM for a desktop each time, undoing the macOS entry's settings, which
need the entry's free RAM and isolated CPUs; `macoine ctl start` starts it as last set. Once
the VM runs, `macoine start` keeps its RAM out of swap and zram, puts its CPU time before the
desktop's, and holds power-profiles-daemon on performance until QEMU exits (the desktop's own
profile comes back by itself). On GNOME's Wayland session it opens the VM's windows through
XWayland (`SDL_VIDEODRIVER=x11`): QEMU aborts there as SDL's Wayland window opens with libdecor's
GTK plugin.

On a desktop, the guest's RAM gets 2 MiB pages as QEMU starts only where Linux lets shmem have
them (`shmem_enabled` at `advise`; Debian's and Ubuntu's default is `never`, and then only QEMU's
`MADV_COLLAPSE` does it, which a busy desktop's memory fails: the VM's `qemu.log` says how much it
got). `sudo scripts/host-tune.sh thp on` sets `advise` at every boot (`off` puts `never` back);
only mappings that ask, such as QEMU's guest RAM, get huge pages. `macoine doctor` lists this and
the host's other notes.

## The macOS entry

```sh
sudo apt install sway passt brightnessctl xwayland foot blueman
./macoine mode install     # one sudo prompt: "macOS (macoine)" joins the boot menu
                           # (--pages 1g: RAM on 1 GiB pages set aside at boot, see below)
./macoine mode boot        # restart into macOS once, through the desktop's Restart (or pick it in the menu)
./macoine mode default macos   # the PC starts macOS by itself from now on (linux: back to Linux)
./macoine mode status
./macoine mode remove      # one sudo prompt: the boot menu is Linux's alone again
```

The entry boots the same kernel into a Linux that runs nothing but the VM:

- **RAM**: all but 4 GiB of it goes to macOS, on 2 MiB transparent huge pages: QEMU puts a memfd
  on them as the VM starts, from the fresh boot's free memory (the entry sets
  `shmem_enabled=advise` and compacts memory first, for that boot alone), and reims-vgpu maps the
  guest's IOSurfaces in place for the GPU. The entry drops Linux's `crashkernel=` (kdump's
  reserve, 512 MiB here), so Linux keeps about 5.3 GiB; QEMU takes about 0.2 GiB beside the
  guest's RAM, and an iGPU's own carve-out (4 GiB here) holds most of the guest's GPU memory.
  Where the guest's GPU memory comes out of RAM (an iGPU's small carve-out), Linux keeps 5 GiB
  instead of 4.
- **RAM on 1 GiB pages instead** (`mode install --pages 1g`): set aside at boot (`hugepages=`),
  one TLB entry a GiB, but from them reims-vgpu copies every IOSurface on the CPU: here the lock
  screen's 4K video took 5.2 ms of copy a frame (20.8 ms at most, 579 frames), and it played
  visibly below 30 fps. That made 2 MiB pages the default; how the two compare beside that is
  not measured.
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
  before and after), or the firmware stops before OpenCore (once here, after a forced power-off:
  45 s with no line of OpenCore's in the VM's `logs/serial.log`), the entry resets the VM, up to
  3 times each.
- **Network**: passt instead of QEMU's built-in SLIRP: 3.2–3.4 Gbit/s host to guest here.
- The VM's RAM never goes to swap or zram, its CPU time comes first, and the OOM killer takes
  other processes before it.
- Shutting macOS down powers the PC off. **Ctrl+Alt+Shift+Backspace** restarts it, into Linux,
  once, whatever the menu's default is.
- **Wi-Fi and Bluetooth** are Linux's: the VM has no radio, and macOS's network (an Ethernet
  card to it) and sound go through Linux's. **Ctrl+Alt+Shift+W** turns Wi-Fi on and opens
  `nmtui` to pick a network; **Ctrl+Alt+Shift+B** turns Bluetooth on and opens Blueman to pair
  a keyboard, mouse or headphones (`bluetoothctl` without Blueman). The window floats over macOS,
  which keeps running at its size; closing it puts macOS back full screen. No password: the
  seat's user may. Devices paired and trusted reconnect at the next boot, in Linux or the entry.
  macOS's own Wi-Fi and Bluetooth stay off: AirDrop, Handoff and other Continuity features don't
  work in the VM.
- A start that fails is tried again 3 s later, then by QEMU's own command outside reims-ctl's
  start; `~/.local/share/macoine/entry-attempts.log` says how each went. If none starts, a bar
  offers the restart into Linux and `~/.local/share/macoine/entry-failures/` keeps a report (the
  session's state and, with `strace` installed, the system calls of one more start).

Why not 100% of the machine: the GPU work (Metal translated to Vulkan, presenting frames) runs on
the host's CPU and memory, beside the vCPUs. The first two cores keep that work off the vCPUs, so
frames don't wait on macOS's own load. `macoine mode status`, run in the entry, shows what Linux
actually has left.

### What install changes

Linux's own entry is untouched and stays the default, until `mode default macos`; the menu shows
for 5 seconds. `install` writes five files (`/etc/grub.d/42_macoine`, and in
`/etc/systemd/system` `macoine.target`, `macoine-session.service` and `macoine-linux.service`,
which restarts into Linux once; `/etc/polkit-1/rules.d/49-macoine.rules` lets the entry's user
start that one unit with no password) and copies `macoine` to `~/.local/bin` (run again, it
refreshes the copy and `~/.config/macoine/sway.conf`, and asks for sudo only where the five files
would change or it cannot read them: Ubuntu keeps `/etc/polkit-1/rules.d` from users); `remove`
deletes the five files and makes Linux the default again. `mode default` sets `GRUB_DEFAULT=saved`
in `/etc/default/grub` the first time, keeping the file as it was beside it (`.macoine-bak`). The
entry sets the VM's RAM, vCPUs, topology and borderless windows as it starts it; `macoine start`
sets a desktop's back: one display, in a window.

The entry logs its user in with no password, into a session that runs only the VM; macOS asks for
its own. Where that is not acceptable, leave Linux the default.

## Keys

The PC keyboard reaches macOS by position: **Super (Windows key) is ⌘ Command**, Alt is ⌥
Option, Ctrl is Control. To have ⌘ next to the space bar as on a Mac, swap them in macOS: System
Settings → Keyboard → Keyboard Shortcuts → Modifier Keys → Option ↔ Command. Fn itself never
leaves the keyboard (the laptop handles it), and the Globe key has no PC equivalent; the laptop's
Fn+volume and Fn+brightness keys work the speakers and the screen. macOS's keyboard layout should
match the physical one (Brazilian ABNT2, for example).

## Speed

- The disk: `./macoine ctl set mac --disk-controller virtio` (after `eject`) puts it on virtio-blk
  with its own iothread, TRIM, io_uring and no second copy in the host's page cache. Its writes
  go as fast as the host's SSD takes them (here 215 MB/s in the guest against 133–196 MB/s
  written directly on the host: a DRAM-less SSD 90% full has little fast cache left). Free space
  on the host's SSD speeds the guest's writes up.
- Video on an AMD GPU: `scripts/build-mesa-linux.sh` builds Mesa 26.2.8's radeonsi VA-API
  driver, with the libdrm it needs, into `~/.local/share/macoine/mesa` (about 5 minutes, no
  root; the system's Mesa stays as it is), and `macoine start` and the macOS entry give it to the
  VM alone. Ubuntu 26.04's Mesa 26.0.8 fails reims-vgpu's check of its video processing (a
  sample comes out changed), so every reference frame of a video is read back and copied by the
  CPU, and macOS's compositor waits behind those copies on the GPU. Measured on the lock
  screen's 4K HEVC wallpaper video, the VM on this laptop's GNOME desktop, three windows of 21 s
  each with the screen awake: 49.2–50.2 frames a second with 52–57 stalls of 3 refreshes or
  more against 53.5–53.8 and 0–1 with 26.2.8, every reference frame landing on the GPU instead
  of 1801 a session copied by the CPU at 4.1–4.5 ms each. Not measured yet in the macOS entry.
  `macoine doctor` says where the build is missing.
- `scripts/measure-frames.sh` counts macOS's frames a second and its stalls from the VM's log
  (it says which log level it needs).
- `scripts/bench-macos-guest.sh` times disk, CPU and memory in the guest over SSH (Remote Login
  on, key login), and a clean `swift build` of one package where the Command Line Tools are
  installed, for before/after comparisons. A start's first run is slower (its first `swift build`
  took 112 s here against 47 to 48 s after): leave it out.
- `sudo scripts/host-tune.sh` holds the host settings that need root, each with its way back:
  `thp on|off`, `compact`, `gpu 3d|auto`, `avic on|off`, `packages`, `status`.
- `scripts/measure-host.sh` samples what the running VM costs the host beside the guest's RAM:
  the lowest `MemAvailable`, the GPU memory the guest's work takes out of RAM, how busy the GPU
  is. The guest's GPU memory is the host's, so on a 16 GB host raise the VM's RAM
  (`./macoine ctl set mac --memory 9G`) only while that lowest `MemAvailable`, under the guest's
  heaviest use, stays clear of zero.

### Measured and left out

On this laptop (Ryzen 7 5700U, a 15 W-class APU whose CPU and GPU share one power budget):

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
- A video's reference frames decoded straight into the guest's surfaces (reims-vgpu's
  `CachedReferences`, its B95), in place of Mesa 26.2.8's video-processing copy of each: the lock
  screen's 4K video, three windows of 21 s on the GNOME desktop, gave 52.4–54.2 frames a second
  against 53.5–53.8, with the GPU 40–43% busy against 51–52%. No gain in frames, and the decoder
  then reads memory Vulkan leaves undocumented to it once acquired.

### Set here and not measured yet

On a 16 GB desktop (a 6-core Zen 3 APU with a 512 MiB carve-out, Debian 13, Linux 7.3), where only
a baseline was timed:

- `--pages thp` against 1 GiB pages in the entry; the VM's swap and CPU protection and the
  performance profile in `macoine start`; Mesa 26.2 against Debian's 25.0 for the VM alone
  (`VK_DRIVER_FILES`); `-smp cores=4,threads=2` pinned against 8 flat vCPUs; AVIC on Zen 3
  (`scripts/host-tune.sh avic on`, never tried with a macOS guest).
- On that desktop the entry's start through reims-ctl, 10 to 18 s into the boot, ends in
  `rvg_graphics_device_create: invalid argument` with no line from the library: five starts of
  four boots, none under `strace` (the one traced start, at about 12 s, ran). The same command
  run directly started at 14 s (traced) and 21 s, and reims-ctl's own at 40 s. The cause is not
  known, nor whether it is the time or the way of starting: the entry's later tries are what
  start macOS there. It was not seen on the laptop while its entry used 1 GiB pages; whether
  2 MiB pages, its default since, bring it there is not known yet (`entry-attempts.log` will say).

## Tuning macOS from inside, with Claude Code

In macOS's Terminal (git asks for the Command Line Tools the first time):

```sh
curl -fsSL https://claude.ai/install.sh | bash
git clone https://github.com/luannzin/macoine ~/macoine && cd ~/macoine/guest && claude
```

[`guest/CLAUDE.md`](guest/CLAUDE.md) keeps that session to macOS itself: it measures with
`guest/measure.sh` before and after, changes one thing at a time, and logs each change with the
command that undoes it in `~/macoine-changes.md`. The Linux host stays out of its reach; what
only the host can fix it leaves for a session on Linux.

## How it works

```
boot menu
├─ Linux              your desktop, as it was: `macoine start` runs the VM in a window
└─ macOS (macoine)    the same kernel, booted into a session that runs only the VM
                      └─ sway ── QEMU on KVM ── macOS Tahoe 26
                                  │               └─ reims-vgpu's kexts and Metal bundle
                                  │                  (in the VM's OpenCore image)
                                  └─ reims-vgpu's library: Metal → Vulkan, on your GPU
```

- **The GPU.** macOS sees a virtual GPU, reims-vgpu's PCI `1234:5247`. reims-vgpu's kexts drive
  it, and its Metal bundle turns macOS's Metal calls into the device's command stream.
  `reims-ctl` puts both in the VM's OpenCore image, so nothing gets installed in macOS. On the
  Linux side, QEMU hands that stream to reims-vgpu's library, which runs it on Vulkan through
  [metal2vulkan](https://github.com/steelbrain/metal2vulkan) and draws each of macOS's displays
  in a window. macOS's video decodes on your GPU too (VA-API, or NVDEC on NVIDIA).
- **The runtime.** `scripts/build-runtime-linux.sh` builds reims-vgpu at a pinned commit with the
  patch queue applied in [`patches/series.txt`](patches/series.txt)'s order. Each patch is meant
  to go upstream; [`patches/README.md`](patches/README.md) says what each one does.
- **macoine.** A Go program with no dependencies (`main.go`, `host.go`, `mode.go`). `macoine ctl`
  runs any reims-ctl command on macoine's data, `start` sizes the VM for a desktop and protects
  it, `doctor` checks the host, and `mode` writes the boot entry: `makePlan` in `mode.go` decides
  the RAM, the CPUs and the pages for this host, and `mode status` shows what it gave.
- **The entry.** A GRUB entry boots the same kernel with the entry's command line (isolated CPUs,
  masked services) into `macoine.target`, where `macoine-session.service` runs sway with macOS's
  displays full screen and starts the VM.
- **The guest.** `scripts/tune-macos-guest.sh` sets macOS up for a VM over SSH, and
  [`guest/CLAUDE.md`](guest/CLAUDE.md) is for a Claude Code session inside macOS.

`python3 tools/logo.py` draws the banner on top into `assets/` (needs Pillow).

## Limits

- x86 macOS runs Intel and universal apps only: Apple-silicon-only apps say "not supported on this
  Mac". Tahoe is the last x86 macOS.
- reims-vgpu's guest drivers load on macOS 26.4 and later.
- No Docker Desktop or VMs inside macOS on an AMD host (macOS's hypervisor needs Intel's VMX).
- GPU speed is your GPU's, through a Metal-to-Vulkan translation: fine for the desktop, apps and
  Safari testing, not a measure of a real Mac's GPU.

## Where it came from

macoine started as a fork of [Reims-Go](https://github.com/Nwflower/Reims-Go), a Windows app
around the same runtime. The Windows app is gone and macoine went its own way; what's left of
Reims-Go is `reims-ctl-virtio-discard-iothread.patch` and a few lines of `main.go`. The VM, its
virtual GPU and its macOS drivers are [steelbrain](https://github.com/steelbrain)'s
[reims-vgpu](https://github.com/steelbrain/reims-vgpu).

## Thanks

[juliosulato](https://github.com/juliosulato) brought macoine up on a 16 GB desktop where it had
never run ([#2](https://github.com/luannzin/macoine/pull/2)): `macoine start`'s protection of the
VM, 2 MiB pages for the entry, `mode default` with its way back to Linux, `host-tune.sh`,
`measure-host.sh`, and the entry's retries when its first start fails there.

## License

Apache-2.0 ([`LICENSE`](LICENSE)); the patches carry their targets' licenses
([`patches/LICENSE`](patches/LICENSE)).
