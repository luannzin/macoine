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
	"syscall"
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
	for _, n := range speedNotes() {
		fmt.Printf("note %s\n", n)
	}
	fmt.Println("reims-ctl doctor:")
	return ctl("doctor")
}

// speedNotes are what on this host costs the VM speed or a clean start, each
// with what to do; none of them stops it.
func speedNotes() []string {
	var notes []string
	thp := readTrim("/sys/kernel/mm/transparent_hugepage/shmem_enabled")
	if strings.Contains(thp, "[never]") {
		notes = append(notes, "transparent huge pages: shmem_enabled is never, so the guest's RAM gets 2 MiB pages "+
			"only from QEMU's MADV_COLLAPSE as it starts, which a busy desktop's fragmented memory fails "+
			"(its log says how much it got): scripts/host-tune.sh thp sets advise")
	}
	if _, err := os.Stat("/usr/bin/Xwayland"); err != nil {
		notes = append(notes, "no Xwayland: sway 1.10 lacks fifo-v1, so SDL opens the VM's windows through X11 (sudo apt install xwayland)")
	}
	if os.Getenv("XDG_SESSION_TYPE") == "wayland" && strings.Contains(os.Getenv("XDG_CURRENT_DESKTOP"), "GNOME") {
		if plugins, _ := filepath.Glob("/usr/lib/*/libdecor/plugins-1/*.so"); len(plugins) > 0 &&
			!slices.ContainsFunc(plugins, func(p string) bool { return !strings.Contains(filepath.Base(p), "gtk") }) {
			notes = append(notes, "GNOME Wayland with libdecor's GTK plugin alone: QEMU aborts as SDL's Wayland window opens; "+
				"macoine start opens it through XWayland (SDL_VIDEODRIVER=x11)")
		}
	}
	if cpuFlag("avic") && !cpuFlag("x2avic") && readTrim("/sys/module/kvm_amd/parameters/avic") == "N" {
		notes = append(notes, "AVIC: this CPU has it (xAPIC only, no x2AVIC) and KVM has it off; untested with macOS guests, "+
			"scripts/host-tune.sh avic on turns it on for an A/B")
	}
	if libs, _ := filepath.Glob("/usr/lib/*/libgallium-*.so"); gpuOwnBytes() > 0 && videoDriver() == "" &&
		len(libs) > 0 && galliumBefore(filepath.Base(libs[0])) {
		notes = append(notes, "video: this Mesa's radeonsi fails reims-vgpu's import check before 26.2, so each "+
			"reference frame of a video (the lock screen's 4K one) is copied by the CPU and the GPU's queue stalls "+
			"behind it: scripts/build-mesa-linux.sh builds 26.2's VA driver for the VM alone")
	}
	var st syscall.Statfs_t
	if syscall.Statfs(dataRoot(), &st) == nil && st.Blocks > 0 && st.Bavail*100/st.Blocks < 15 {
		notes = append(notes, fmt.Sprintf("the VM's disk is on a filesystem %d%% full: an SSD's writes slow down as its free space goes",
			100-st.Bavail*100/st.Blocks))
	}
	return notes
}

// videoDriver is the directory of the radeonsi VA-API driver scripts/build-mesa-linux.sh built
// (its mesa/current), "" where there is none.
func videoDriver() string {
	dri := filepath.Join(dataRoot(), "mesa", "current", "lib", "dri")
	if _, err := os.Stat(filepath.Join(dri, "radeonsi_drv_video.so")); err != nil {
		return ""
	}
	return dri
}

// videoEnv is the VM's environment for its VA-API: the driver videoDriver found, with its own
// libdrm ahead of the system's in QEMU's process (one libdrm_amdgpu a process: RADV and the VA
// driver share its GPU device). Where there is none it clears the three, and the VM takes the
// system's driver.
func videoEnv() []string {
	dri, lib, name := videoDriver(), "", ""
	if dri != "" {
		lib, name = filepath.Dir(dri), "radeonsi"
	}
	return []string{"--env", "LD_LIBRARY_PATH=" + lib, "--env", "LIBVA_DRIVERS_PATH=" + dri, "--env", "LIBVA_DRIVER_NAME=" + name}
}

// galliumBefore says whether a libgallium file's Mesa version ("libgallium-26.0.8-1ubuntu0.3.so")
// is older than 26.2, whose radeonsi passes the import check; one it cannot read is not.
func galliumBefore(name string) bool {
	var ma, mi int
	if _, err := fmt.Sscanf(strings.TrimPrefix(name, "libgallium-"), "%d.%d", &ma, &mi); err != nil {
		return false
	}
	return ma < 26 || ma == 26 && mi < 2
}

// cpuFlag says whether /proc/cpuinfo's first CPU lists the flag.
func cpuFlag(flag string) bool {
	b, _ := os.ReadFile("/proc/cpuinfo")
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(k) == "flags" {
			return slices.Contains(strings.Fields(v), flag)
		}
	}
	return false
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
