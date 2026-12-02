#!/usr/bin/env bash
# The guest's frames over the next SECS seconds, from reims-vgpu's present timing lines in the
# running VM's qemu.log: presents a second, and the gaps between presents in the device's 60 Hz
# refreshes (1: a frame at every refresh; 2: one refresh missed; 3 or more: a stall of 50 ms or
# more). The VM logs those lines from a start after
#   macoine ctl set VM --log-level 'info,reims_vgpu::graphics::present_timing=debug'
# (--log-level info puts it back: about 60 lines a second). A screen macOS has put to sleep
# (its lock screen does after about 20 s) still presents, slowly: keep it awake while measuring.
#
#   scripts/measure-frames.sh [seconds] [vm]     (default 20 s, VM "mac")
set -euo pipefail
SECS=${1:-20}
VM=${2:-mac}
DATA=${MACOINE_DATA:-${XDG_DATA_HOME:-$HOME/.local/share}/macoine}
LOG=$DATA/data/reims-ctl/vms/$VM/logs/qemu.log
[[ -r $LOG ]] || { echo "no $LOG" >&2; exit 1; }
from=$(wc -l <"$LOG")
sleep "$SECS"
tail -n +"$((from + 1))" "$LOG" | awk '
/a present taken/ {
  match($0, /after refresh [0-9]+/); r = substr($0, RSTART + 14, RLENGTH - 14) + 0
  if (n++) { g = r - p; gaps[g]++; if (g >= 3) stalls++ } else first = r
  p = r
}
END {
  if (n < 2) { print "presents: " n " (none logged: see the log level above)"; exit 1 }
  printf "presents        : %d in %.1f s, %.1f a second\n", n, (p - first) / 60, n * 60 / (p - first)
  printf "gaps, refreshes :"; for (g in gaps) printf " %s:%d", g, gaps[g]; print ""
  printf "stalls (3+)     : %d\n", stalls
}'
