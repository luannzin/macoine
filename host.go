package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

func doctor() error {
	line := func(ok bool, what, detail string) {
		mark := "ok  "
		if !ok {
			mark = "FAIL"
		}
		fmt.Printf("%s %s: %s\n", mark, what, detail)
	}
	kvm := kvmProblem()
	line(kvm == "", "kvm", or(kvm, "/dev/kvm opens read-write"))
	tsc := tscProblem()
	line(tsc == "", "tsc", or(tsc, "stable: the VM's CPUs share one clock"))
	k := newestKernel(7, 2)
	line(k != "", "kernel for the macOS entry", or(k, "none installed is 7.2 or later (Ubuntu 26.04: sudo apt install linux-oem-26.04b)"))
	fmt.Println("reims-ctl doctor:")
	return ctl("doctor")
}

// or is a, else (where a is its type's zero) b.
func or[T comparable](a, b T) T {
	var zero T
	if a != zero {
		return a
	}
	return b
}

func kvmProblem() string {
	f, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0)
	switch {
	case err == nil:
		f.Close()
		return ""
	case errors.Is(err, os.ErrNotExist):
		return "no /dev/kvm: enable VT-x/AMD-V in the firmware and load the kvm module"
	default:
		return "this user may not open /dev/kvm: sudo usermod -aG kvm $USER, then log in again"
	}
}

// tscProblem: with the TSC out of Linux's clocksources KVM can't keep the VM's
// CPUs in step, and macOS panics as it boots ("Non-monotonic time").
func tscProblem() string {
	b, err := os.ReadFile("/sys/devices/system/clocksource/clocksource0/available_clocksource")
	if err != nil || slices.Contains(strings.Fields(string(b)), "tsc") {
		return ""
	}
	return "Linux marked the TSC unstable at boot: add tsc=nowatchdog to GRUB_CMDLINE_LINUX_DEFAULT " +
		"in /etc/default/grub, run sudo update-grub and restart"
}

// memInfoGiB reads one /proc/meminfo line ("MemTotal:") in GiB.
func memInfoGiB(key string) float64 {
	b, _ := os.ReadFile("/proc/meminfo")
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[0] == key {
			kb, _ := strconv.ParseFloat(f[1], 64)
			return kb / (1 << 20)
		}
	}
	return 0
}

// cores lists the CPUs of each physical core (SMT siblings), first core first.
func cores() [][]int {
	paths, _ := filepath.Glob("/sys/devices/system/cpu/cpu[0-9]*/topology/thread_siblings_list")
	seen := map[string]bool{}
	var out [][]int
	for _, p := range paths {
		b, err := os.ReadFile(p)
		s := strings.TrimSpace(string(b))
		if err != nil || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, parseCPUList(s))
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
	return out
}

// parseCPUList reads the kernel's CPU list format: "0-1", "0,8", "4-15".
func parseCPUList(s string) []int {
	var out []int
	for _, part := range strings.Split(s, ",") {
		lo, hi, ranged := strings.Cut(part, "-")
		a, _ := strconv.Atoi(lo)
		b := a
		if ranged {
			b, _ = strconv.Atoi(hi)
		}
		for c := a; c <= b; c++ {
			out = append(out, c)
		}
	}
	return out
}

// cpuList writes CPUs in the kernel's format, sorted, runs as ranges.
func cpuList(cpus []int) string {
	cpus = slices.Sorted(slices.Values(cpus))
	var parts []string
	for i := 0; i < len(cpus); {
		j := i
		for j+1 < len(cpus) && cpus[j+1] == cpus[j]+1 {
			j++
		}
		if j > i {
			parts = append(parts, fmt.Sprintf("%d-%d", cpus[i], cpus[j]))
		} else {
			parts = append(parts, strconv.Itoa(cpus[i]))
		}
		i = j + 1
	}
	return strings.Join(parts, ",")
}

// screens are the connected outputs (DRM connector names such as eDP-1),
// the built-in panel first.
func screens() []string {
	paths, _ := filepath.Glob("/sys/class/drm/card*-*/status")
	var out []string
	for _, p := range paths {
		if b, _ := os.ReadFile(p); strings.TrimSpace(string(b)) == "connected" {
			_, name, _ := strings.Cut(filepath.Base(filepath.Dir(p)), "-") // card1-eDP-1
			out = append(out, name)
		}
	}
	return builtinFirst(out)
}

// builtinFirst puts a laptop's built-in panel before the other screens.
func builtinFirst(names []string) []string {
	builtin := func(n string) bool {
		return strings.HasPrefix(n, "eDP") || strings.HasPrefix(n, "LVDS") || strings.HasPrefix(n, "DSI")
	}
	sort.SliceStable(names, func(i, j int) bool { return builtin(names[i]) && !builtin(names[j]) })
	return names
}

// newestKernel is the newest /boot kernel at major.minor or later, "" if none.
func newestKernel(major, minor int) string {
	paths, _ := filepath.Glob("/boot/vmlinuz-*")
	best, bma, bmi := "", major, minor
	for _, p := range paths { // in name order, so a later build of one version wins
		var ma, mi int
		if _, err := fmt.Sscanf(strings.TrimPrefix(filepath.Base(p), "vmlinuz-"), "%d.%d", &ma, &mi); err != nil {
			continue
		}
		if ma > bma || ma == bma && mi >= bmi {
			best, bma, bmi = p, ma, mi
		}
	}
	return best
}
