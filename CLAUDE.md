# macoine: notes for a Claude Code session

macoine runs x86-64 macOS Tahoe 26 in a KVM virtual machine on a Linux PC, with Metal on the
host's Vulkan driver through [reims-vgpu](https://github.com/steelbrain/reims-vgpu). It is a small
Go program (`main.go`, `host.go`, `mode.go`) that drives reims-vgpu's `reims-ctl`, a patch queue
for the runtime (`patches/`), and shell scripts (`scripts/`). The README is the user's manual:
read it first, and keep it true as the code changes. It started as a fork of Nwflower/Reims-Go and
is its own project now (README, "Where it came from"). `tools/logo.py` draws the README's banner
into `assets/` (the dusk palette of luannzin's lines: `luannzin-online-presence/CLAUDE.md`).

## Build and test

```sh
scripts/build-runtime-linux.sh                   # the runtime, about 10 minutes the first time
scripts/build-mesa-linux.sh                      # AMD: Mesa 26.2's VA driver for the VM, about 5 minutes
PATH=/usr/lib/go-1.26/bin:$PATH go vet ./...
PATH=/usr/lib/go-1.26/bin:$PATH go test ./...    # needs no VM; the GRUB test needs grub-script-check
PATH=/usr/lib/go-1.26/bin:$PATH go build         # ./macoine
bash -n scripts/*.sh
```

The macOS entry runs `~/.local/bin/macoine`, a copy `mode install` makes: after a change to
`mode.go`, run `mode install` again (or copy the binary there) or the entry runs the old one.

## Rules of this project

- **Measure, one change at a time.** A tuning becomes a default only when
  `scripts/bench-macos-guest.sh` shows it beyond the noise: three runs after one warm-up run, the
  guest's load settled first, `scripts/measure-host.sh` alongside. What was measured and rejected
  goes under "Measured and left out" in the README; what is set but not measured is listed there as
  such. Say which of the two a claim is. Smoothness is measured the same way with
  `scripts/measure-frames.sh` (frames a second and stalls, from the present timing log), the
  screen kept awake.
- **Never weaken the host's security** to gain speed: CPU vulnerability mitigations stay on
  (no `mitigations=off`, no `vmscape=off`), unless the machine's owner asks for it in so many
  words.
- **Ask before sending a machine's details anywhere**: benchmarks that publish results, bug
  reports with hardware, logs. Some of these PCs belong to an employer.
- Every host change that needs root goes through `scripts/host-tune.sh` or `macoine mode`, each
  with its way back. Reboots are the user's to start.

## Bringing up a new PC

1. Look before changing anything: `./macoine doctor`, CPU and core layout
   (`lscpu`, `/sys/devices/system/cpu/cpu*/topology/thread_siblings_list`), RAM, the GPU and its
   own memory (`/sys/class/drm/card*/device/mem_info_vram_total` on amdgpu), kernel (7.2 or later
   for the entry), Mesa version, desktop and session type, free disk space. Tell the user what
   `makePlan` (`mode.go`) gives this host: `./macoine mode status`.
2. Build the runtime and `macoine`, create the VM with an SSH port
   (`./macoine ctl create mac --macos tahoe --ssh-port 2222 --start`) and install macOS as the
   README says. The download is about 18 GB. Mind the disk names in Disk Utility (README, "Use").
3. After Setup Assistant: `ctl eject`, the SSH key, `scripts/tune-macos-guest.sh`. Ask the user
   whether they want Reduce Transparency: it makes Tahoe plainer.
4. Baseline, then one change at a time: virtio disk, `host-tune.sh thp on`, `macoine start`'s
   protection, on AMD the VA driver (`doctor` says when it is needed), then the entry
   (`mode install`, its 2 MiB pages against `--pages 1g`).
5. Only then offer `mode default macos`, and say what it means: the PC logs into Linux with no
   password to run the VM.

A host's GPU memory decides a lot. An iGPU with a large carve-out (4 GiB) holds the guest's GPU
memory there; with a small one (512 MiB) it comes out of RAM, and reims-vgpu lets its IOSurface
caches grow to half the memory the GPU shares with the CPU. `hostKeepGiB` in `mode.go` is a first
guess at the margin, not a measured one.

## Known problems

- **GNOME Wayland**: QEMU aborts as SDL's Wayland window opens
  (`reims_graphics_event_bh: Assertion 'bql_locked()' failed`), a race, with libdecor's GTK plugin
  the only one installed. `macoine start` sets `SDL_VIDEODRIVER=x11`; `macoine ctl start` does not.
  Suspected cause, from reading the sources, with no backtrace: the plugin iterates the default
  GLib main context on SDL's thread, which QEMU's main loop shares.
- **The OpenCore disk is writable and looks like the others** in Disk Utility. Erasing it loses
  the VM's Mac identity. Recovery: `reims-util opencore` with the identity (`--model --serial
  --mlb --uuid --rom --no-ovmf`), then `macoine ctl update-opencore VM --boot-selection false`.
- **`update-opencore --boot-selection true`** made an image that halts with
  `OC: Driver OpenRuntime.efi at 0 cannot be found!` (reims-vgpu `3731afd`, one try each way).
- **The entry's first start on one desktop** fails with `rvg_graphics_device_create: invalid
  argument` (README, "Set here and not measured yet"). `startWithRetries` in `mode.go` works
  around it; `~/.local/share/macoine/entry-attempts.log` and `entry-failures/` hold what each
  boot did. A file `~/.local/share/macoine/trace-next-start` makes the next boot's first start run
  under `strace`, once. Ruled out by test: the entry's VM settings, sway and XWayland, CPU
  affinity, the open-files limit, the session's PAM and logind setup, the network coming up. The
  library's refusals before its logger exists (`reims-vgpu-c/src/memory.rs`) are silent, so the
  log says nothing.
- **1 GiB pages make reims-vgpu copy every IOSurface**: its device maps guest RAM in place only
  from pages of the host's size (`vendor/qemu/hw/display/reims-graphics-pci.c`,
  `reims_graphics_add_memory_range`). On the laptop the lock screen's 4K video then took 5.2 ms
  of CPU copy a frame (the VM's `qemu.log`, "the CPU copied N, X ms each" as a video session
  ends) and played visibly slow, so `mode install` defaults to 2 MiB pages since 2026-12-01 and
  `--pages 1g` is the opt-in. The two are not otherwise compared.
- **radeonsi before Mesa 26.2 fails reims-vgpu's video import check** (`in place: NV12 Err`,
  `P010 Err` in `qemu.log`; `vaapi-probe` in reims-vgpu's examples shows it without a VM), so
  with 2 MiB pages too every reference frame is copied by the CPU and WindowServer's GPU work
  waits 7–10 ms behind those copies. `scripts/build-mesa-linux.sh` is the fix (README, "Speed").
  What is left on 26.2.8: a present waits about 6 ms (median) for WindowServer's GPU work, which
  starts that long after its commit; cause not found. Not the video-processing copy of each
  reference: decoding references straight into their caches (README, "Measured and left out")
  took the GPU from about 51% to 41% busy and left that wait and the frames a second as they were.
- `macoine ctl stop` with macOS at its login window or its lock screen answered "powered off",
  not "shut down" (three times), and macOS then asks for the password at its next boot: no
  automatic login. Once, the start after such a power-off stopped at the TianoCore logo with no
  OpenCore line in `serial.log`; a QMP `system_reset` booted it. The entry resets that by itself
  (`modeRun`, 45 s with no "EB|"); `macoine start` does not.
- To measure the lock screen from Linux: Control-Command-Q over QMP (`send-key`) locks macOS;
  its screen sleeps about 20 s on, and absolute pointer moves (`input-send-event`) keep it awake.
  Relative ones did not wake it. A QMP `screendump` shows what the screen shows.
- The runtime's sources are in `.build/src/reims-vgpu` after a build: read them rather than guess.
