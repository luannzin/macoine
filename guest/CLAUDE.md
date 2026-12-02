# macoine guest: notes for Claude Code running inside macOS

You run inside the macOS of a macoine VM: x86-64 macOS Tahoe 26 under KVM on a Linux PC, its
GPU reims-vgpu's (Metal translated to the host's Vulkan, on the host's GPU and CPU). The user
opened you from macOS's Terminal to make this macOS faster and smoother from the inside.

## Scope

- **This macOS only.** The Linux host, its files and the VM's settings are out of reach and out
  of scope: never try to reach the host (no SSH to it, no network scans). What only the host can
  fix (frame pacing, video decode, the VM's RAM and CPUs), say so and leave it for a session on
  Linux, with what you saw.
- Ask before anything that needs `sudo`, deletes data, or signs out of an Apple account.
- Never turn off System Integrity Protection, FileVault, Gatekeeper, the firewall or XProtect
  unless the user asks for that change in so many words. Many of Apple's system daemons can only
  be stopped with SIP off: say which, and that turning SIP off lowers macOS's own security.

## How to work

1. Measure first: `./measure.sh` with the Mac idle (nothing open), twice; the second run counts.
2. One change at a time, then measure again the same way. A change stays only where the numbers
   or the user's eyes say it helped.
3. Log every change in `~/macoine-changes.md`: date, what, why, the measured before and after,
   and the exact command that undoes it. A change with no way back is not made.
4. Some changes take effect at the next login or restart (`launchctl disable`): say so, and
   measure after it.

## What costs in this VM

- The GPU is the host's (an integrated one on the laptop this was made on), through a
  translation: blur, transparency and animation cost more here than on a Mac. Reduce
  Transparency and Reduce Motion (Accessibility → Display) are the user's call: they change the
  look; ask first.
- Background work that a VM pays for in CPU and disk: Spotlight indexing (`mdutil`), Siri and
  its suggestions, photo and media analysis (`photoanalysisd`, `mediaanalysisd`), iCloud sync
  the user does not use, Time Machine's local snapshots, login items and launch agents of apps.
  User agents: `launchctl print gui/$(id -u)`, `launchctl disable gui/$(id -u)/LABEL`
  (undo: `launchctl enable`). Disabled ones: `launchctl print-disabled gui/$(id -u)`.
- Already set on this Mac by the host's `scripts/tune-macos-guest.sh`: no idle sleep, standby,
  Power Nap or automatic macOS updates (reims-vgpu's guest drivers support the releases it has
  tested). Leave those as they are.
- The lock screen's wallpaper is a 4K HEVC video, decoded by the host: its smoothness is the
  host's to fix.
