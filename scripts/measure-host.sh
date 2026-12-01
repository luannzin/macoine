#!/usr/bin/env bash
# Samples what a running VM costs this host beside the guest's RAM, once a
# second, and prints the extremes. For sizing the guest's RAM: the GPU memory the
# guest's work takes is the host's, not the guest's, and on an iGPU with a small
# carve-out it comes out of RAM. Raise the guest's RAM only while the lowest
# MemAvailable, measured under the guest's heaviest use, stays clear of zero.
#
#   scripts/measure-host.sh [seconds] [vm]     (default 60 s, VM "mac"; Ctrl+C or SIGTERM ends it early)
#
# - MemAvailable, lowest: what Linux could still give out.
# - GPU memory out of RAM (amdgpu's GTT) and in the carve-out (VRAM), highest.
# - GPU busy, mean and highest (amdgpu's gpu_busy_percent).
# - QEMU's resident memory, highest: the guest's RAM and what QEMU holds beside it.
# The GPU lines read amdgpu's sysfs files and say "n/a" under another driver.
set -euo pipefail
SECS=${1:-60}
VM=${2:-mac}
DATA=${MACOINE_DATA:-${XDG_DATA_HOME:-$HOME/.local/share}/macoine}
PIDFILE=$DATA/data/reims-ctl/vms/$VM/qemu.pid
PID=$(cat "$PIDFILE" 2>/dev/null || true)
if [[ -z $PID || ! -d /proc/$PID ]]; then
  echo "VM \"$VM\" is not running (no live process in $PIDFILE)" >&2
  exit 1
fi

# sum prints the sum of the files' numbers, or nothing where there are none.
sum() { cat "$@" 2>/dev/null | awk '{s += $1; n++} END {if (n) print s}'; }
mib() { [[ -n $1 ]] && echo "$(($1 >> 20)) MiB" || echo "n/a"; }

n=0 avail_min='' gtt_max='' vram_max='' busy_sum=0 busy_max='' rss_max=0
report() {
  echo "samples                 : $n, one a second"
  echo "MemAvailable, lowest    : $((${avail_min:-0} >> 10)) MiB"
  echo "GPU memory out of RAM   : $(mib "$gtt_max") at most (GTT)"
  echo "GPU memory in carve-out : $(mib "$vram_max") at most (VRAM)"
  if [[ -n $busy_max ]]; then
    echo "GPU busy                : $((busy_sum / n))% mean, $busy_max% at most"
  else
    echo "GPU busy                : n/a"
  fi
  echo "QEMU resident memory    : $((rss_max >> 10)) MiB at most"
}
trap 'report; exit 0' INT TERM

while ((n < SECS)) && [[ -d /proc/$PID ]]; do
  avail=$(awk '/^MemAvailable:/ {print $2}' /proc/meminfo)
  [[ -z $avail_min ]] || ((avail < avail_min)) && avail_min=$avail
  gtt=$(sum /sys/class/drm/card*/device/mem_info_gtt_used)
  [[ -n $gtt ]] && { [[ -z $gtt_max ]] || ((gtt > gtt_max)); } && gtt_max=$gtt
  vram=$(sum /sys/class/drm/card*/device/mem_info_vram_used)
  [[ -n $vram ]] && { [[ -z $vram_max ]] || ((vram > vram_max)); } && vram_max=$vram
  busy=$(sum /sys/class/drm/card*/device/gpu_busy_percent)
  if [[ -n $busy ]]; then
    busy_sum=$((busy_sum + busy))
    [[ -z $busy_max ]] || ((busy > busy_max)) && busy_max=$busy
  fi
  rss=$(awk '/^VmRSS:/ {print $2}' "/proc/$PID/status" 2>/dev/null || echo 0)
  ((rss > rss_max)) && rss_max=$rss
  n=$((n + 1))
  sleep 1
done
report
