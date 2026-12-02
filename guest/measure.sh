#!/bin/bash
# What this macOS spends at rest, for before/after comparisons: run it with nothing open, twice,
# and compare the second runs. No sudo.
set -euo pipefail
echo "macOS $(sw_vers -productVersion), $(sysctl -n hw.ncpu) CPUs, $(($(sysctl -n hw.memsize) >> 30)) GiB, up$(uptime | sed 's/.*up\([^,]*\),.*/\1/')"
echo "processes   : $(ps -A | tail -n +2 | wc -l | tr -d ' ')"
echo "swap        : $(sysctl -n vm.swapusage)"
# top's first sample is since boot: its second, 5 s on, is the rest's, with the 8 busiest.
top -l 2 -s 5 -o cpu -n 8 -stats command,cpu,mem | awk '/^Processes:/ {n++} n == 2'
