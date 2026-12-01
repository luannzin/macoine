#!/usr/bin/env bash
# Host settings for the macOS VM that need root, one at a time, each undone by
# its own "off". None of them touches the CPU's vulnerability mitigations.
#
#   sudo scripts/host-tune.sh status
#   sudo scripts/host-tune.sh thp on|off       shmem on 2 MiB pages where QEMU asks (persistent)
#   sudo scripts/host-tune.sh compact          compact memory now, before a VM starts
#   sudo scripts/host-tune.sh gpu 3d|auto      amdgpu's full-screen 3D power profile (until reboot)
#   sudo scripts/host-tune.sh avic on|off      KVM's AVIC, for an A/B (until reboot; VMs stopped)
#   sudo scripts/host-tune.sh packages         sway, brightnessctl, xwayland, and what a private
#                                              Mesa build needs
#
# - thp: /sys/kernel/mm/transparent_hugepage/shmem_enabled to advise (Debian's
#   default is never), through /etc/tmpfiles.d/macoine-thp.conf so it holds at
#   every boot. Only mappings that ask for huge pages get them: QEMU asks for
#   the guest's RAM (MADV_HUGEPAGE), so its prealloc takes 2 MiB pages as it
#   faults, and khugepaged collapses later what it missed; other programs' shmem
#   stays as it was. reims-vgpu upstream measures with advise (its docs/qemu.md).
# - avic: unloads and loads kvm_amd with avic=1. The CPU must have the avic
#   flag; Zen 3 has no erratum 1235 (Zen 2's). Off by the same way back.
set -euo pipefail
THP=/sys/kernel/mm/transparent_hugepage/shmem_enabled
CONF=/etc/tmpfiles.d/macoine-thp.conf

need_root() { [[ $EUID == 0 ]] || { echo "run it with sudo" >&2; exit 1; }; }
no_vms() {
  if pgrep -x qemu-system-x86_64 >/dev/null; then
    echo "a QEMU runs: stop the VM first (macoine ctl stop mac)" >&2
    exit 1
  fi
}
cards() { for d in /sys/class/drm/card*/device; do [[ -e $d/pp_power_profile_mode ]] && echo "$d"; done; }

case ${1:-status} in
status)
  echo "shmem THP      : $(cat $THP)$([[ -e $CONF ]] && echo " ($CONF)")"
  echo "AVIC           : $(cat /sys/module/kvm_amd/parameters/avic 2>/dev/null || echo n/a)"
  for d in $(cards); do
    echo "GPU $(basename "$(readlink -f "$d")"): $(cat "$d/power_dpm_force_performance_level"), profile $(awk '/\*/ {sub(/\*.*/, "", $2); print $2; f=1} END {if (!f) print "none (auto)"}' "$d/pp_power_profile_mode")"
  done
  echo "power profile  : $(powerprofilesctl get 2>/dev/null || echo n/a)"
  ;;
thp)
  need_root
  case ${2:-} in
  on)
    echo "w $THP - - - - advise" >"$CONF"
    echo advise >"$THP"
    ;;
  off)
    rm -f "$CONF"
    echo never >"$THP"
    ;;
  *) echo "thp on|off" >&2; exit 1 ;;
  esac
  echo "shmem THP: $(cat $THP)"
  ;;
compact)
  need_root
  echo 1 >/proc/sys/vm/compact_memory
  grep -E '^(MemFree|MemAvailable)' /proc/meminfo
  ;;
gpu)
  need_root
  for d in $(cards); do
    case ${2:-} in
    3d) echo manual >"$d/power_dpm_force_performance_level" && echo 1 >"$d/pp_power_profile_mode" ;;
    auto) echo auto >"$d/power_dpm_force_performance_level" ;;
    *) echo "gpu 3d|auto" >&2; exit 1 ;;
    esac
    echo "$d: $(cat "$d/power_dpm_force_performance_level")"
  done
  ;;
avic)
  need_root
  grep -qw avic /proc/cpuinfo || { echo "this CPU has no AVIC" >&2; exit 1; }
  case ${2:-} in on) v=1 ;; off) v=0 ;; *) echo "avic on|off" >&2; exit 1 ;; esac
  no_vms
  modprobe -r kvm_amd
  modprobe kvm_amd avic=$v
  echo "AVIC: $(cat /sys/module/kvm_amd/parameters/avic)"
  ;;
packages)
  need_root
  apt-get install -y sway brightnessctl xwayland \
    glslang-tools libx11-xcb-dev libxcb-dri3-dev libxcb-present-dev libxcb-randr0-dev \
    libxcb-xfixes0-dev libxcb-sync-dev libxcb-shm0-dev libxcb-glx0-dev libxcb-keysyms1-dev \
    libxshmfence-dev libxxf86vm-dev libelf-dev libdisplay-info-dev libexpat1-dev
  ;;
*)
  sed -n '2,13p' "$0" >&2
  exit 1
  ;;
esac
