#!/usr/bin/env bash
# Sets a running macOS guest up for the VM, over SSH: once after installing
# macOS, with Remote Login on and key login as for bench-macos-guest.sh. sudo in
# the guest asks for its password once. Safe to run again.
#
#   scripts/tune-macos-guest.sh [user@host] [port]     (default $USER@127.0.0.1 2222)
#
# - Reduce Transparency and Reduce Motion: every blur and animation is drawn by
#   the host's GPU through a Metal-to-Vulkan translation, and an iGPU is the
#   VM's slowest part. They went live as System Settings opened its
#   Accessibility pane, which the script does.
# - No idle sleep, standby, Power Nap or disk sleep: reims-ctl gives the guest
#   no ACPI S3, so idle sleep only reaches a "dark wake" (upstream's
#   docs/qemu.md). The display still sleeps on its timer.
# - No automatic installs of macOS updates (downloads stay as set): reims-vgpu's
#   guest drivers support the releases upstream has tested, so take an update
#   once upstream supports it.
set -euo pipefail
TARGET=${1:-$USER@127.0.0.1}
PORT=${2:-2222}
KEY=${MACOINE_VM_KEY:-$HOME/.ssh/macoine_vm}
ssh -t -i "$KEY" -p "$PORT" -o BatchMode=yes "$TARGET" '
defaults write com.apple.universalaccess reduceTransparency -bool true
defaults write com.apple.universalaccess reduceMotion -bool true
open "x-apple.systempreferences:com.apple.Accessibility-Settings.extension?Display"
sudo -p "guest password for sudo: " sh -c "pmset -a sleep 0 standby 0 powernap 0 proximitywake 0 disksleep 0 hibernatemode 0 &&
  rm -f /var/vm/sleepimage &&
  defaults write /Library/Preferences/com.apple.SoftwareUpdate AutomaticallyInstallMacOSUpdates -bool false"
rc=$?
sleep 2
killall "System Settings" 2>/dev/null
[ $rc = 0 ] && echo "tuned: reduce transparency and motion, no idle sleep, no automatic macOS installs"
exit $rc
'
