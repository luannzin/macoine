// Command macoine runs macOS as a boot entry beside Linux: a "macOS" entry in
// GRUB boots a Linux that only runs a reims-vgpu macOS VM, tuned for it and full
// screen on every screen. Linux's own entry stays as it was.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

const usage = `macoine: macOS as a boot entry beside Linux

  macoine                 reims-ctl's interface: create, start and edit VMs
  macoine ctl ARGS...     any reims-ctl command (macoine ctl help)
  macoine start [VM]      start the VM on this desktop, sized for one
  macoine doctor          check this host
  macoine mode install    add the "macOS" boot entry, tuned for this host
  macoine mode boot       restart into macOS once
  macoine mode default macos|linux   what the boot menu starts by default
  macoine mode status     what is installed and what it sets
  macoine mode remove     take the boot entry out again

Data: $MACOINE_DATA, else ~/.local/share/macoine. The runtime comes from
scripts/build-runtime-linux.sh.
`

func main() {
	args := os.Args[1:]
	cmd := ""
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "", "tui":
		err = ctl()
	case "ctl":
		err = ctl(args...)
	case "start":
		err = start(args)
	case "doctor":
		err = doctor()
	case "mode":
		err = mode(args)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		err = fmt.Errorf("unknown command %q\n\n%s", cmd, usage)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "macoine:", err)
		os.Exit(1)
	}
}

// dataRoot holds the runtimes and reims-ctl's settings, VMs and downloads.
func dataRoot() string {
	if v := os.Getenv("MACOINE_DATA"); v != "" {
		return v
	}
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "macoine")
}

// runtimeDir is the runtime in use: build-runtime-linux.sh points it at its
// latest build.
func runtimeDir() string { return filepath.Join(dataRoot(), "runtimes", "current") }

// ctlCommand runs reims-ctl of the runtime on the data root's files, with the
// runtime's QEMU and reims-util.
func ctlCommand(args ...string) *exec.Cmd {
	root, rt := dataRoot(), runtimeDir()
	c := exec.Command(filepath.Join(rt, "bin", "reims-ctl"), args...)
	c.Env = append(os.Environ(),
		"XDG_CONFIG_HOME="+filepath.Join(root, "config"),
		"XDG_DATA_HOME="+filepath.Join(root, "data"),
		"XDG_CACHE_HOME="+filepath.Join(root, "cache"),
		"REIMS_CTL_QEMU="+filepath.Join(rt, "qemu", "bin", "qemu-system-x86_64"),
		"PATH="+filepath.Join(rt, "bin")+":"+os.Getenv("PATH"))
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c
}

func ctl(args ...string) error {
	if _, err := os.Stat(filepath.Join(runtimeDir(), "bin", "reims-ctl")); err != nil {
		return fmt.Errorf("no runtime in %s: build one with scripts/build-runtime-linux.sh", runtimeDir())
	}
	return ctlCommand(args...).Run()
}

// ctlQuiet runs reims-ctl with its output kept for an error.
func ctlQuiet(args ...string) error {
	c := ctlCommand(args...)
	c.Stdin, c.Stdout, c.Stderr = nil, nil, nil
	if out, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("reims-ctl %s: %s", args[0], or(strings.TrimSpace(string(out)), err.Error()))
	}
	return nil
}

// start runs a VM on this desktop with what a desktop leaves it: 60% of the
// RAM (QEMU takes all of it as the VM starts) and all but four CPUs, shared,
// and none of the macOS entry's settings, which its 1 GiB pages and isolated
// CPUs back: one display again, in a window with its title bar, where the
// entry left one borderless on every screen. Once it runs, its RAM stays out of swap and zram and its CPU time
// comes before the desktop's (protect), and the power profile stays on
// performance while it lives (holdPerformance).
func start(args []string) error {
	vm, err := pickVM(args)
	if err != nil {
		return err
	}
	mem := max(int(memInfoGiB("MemTotal:")*0.6), 4)
	if err := ctlQuiet(append([]string{"set", vm, "--memory", fmt.Sprintf("%dG", mem), "--cpus", strconv.Itoa(max(runtime.NumCPU()-4, 2)),
		"--displays", "1", "--borderless", "false",
		"--extra-args", "", "--env", "REIMS_VGPU_WINDOW=", "--env", "SDL_VIDEODRIVER=" + desktopSDLDriver()}, videoEnv()...)...); err != nil {
		return err
	}
	if err := ctl("start", vm); err != nil {
		return err
	}
	pid, err := vmPID(vm)
	if err != nil {
		return err
	}
	if err := protect(pid); err != nil {
		fmt.Fprintln(os.Stderr, "macoine: VM RAM and CPU priority not set:", err)
	}
	if err := holdPerformance(pid); err != nil {
		fmt.Fprintln(os.Stderr, "macoine: power profile left as it was:", err)
	}
	return nil
}

// desktopSDLDriver is the SDL video driver the VM's windows need on this
// desktop: x11 (through XWayland) on GNOME's Wayland session, where SDL's
// Wayland driver decorates its windows through libdecor's GTK plugin, whose
// GLib main context QEMU's main loop shares, and QEMU aborts as the window
// opens (the abort is in reims_graphics_event_bh, on bql_locked()). Elsewhere
// none: SDL picks.
func desktopSDLDriver() string {
	if os.Getenv("XDG_SESSION_TYPE") == "wayland" && strings.Contains(os.Getenv("XDG_CURRENT_DESKTOP"), "GNOME") {
		return "x11"
	}
	return ""
}

// vmPID is the running VM's QEMU process, from the pid file reims-ctl writes.
func vmPID(vm string) (int, error) {
	b, err := os.ReadFile(filepath.Join(dataRoot(), "data", "reims-ctl", "vms", vm, "qemu.pid"))
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(b)))
}

// holdPerformance puts power-profiles-daemon on its performance profile until
// QEMU exits: a hold, which the daemon drops by itself as its holder ends, so
// the desktop's own profile comes back with no step of ours. On amd-pstate-epp
// it moves the energy preference from balance_performance to performance.
// No daemon, no hold.
func holdPerformance(pid int) error {
	ppc, err := exec.LookPath("powerprofilesctl")
	if err != nil {
		return nil
	}
	c := exec.Command(ppc, "launch", "--profile", "performance", "--reason", "macOS VM (macoine)", "--",
		"tail", "--pid="+strconv.Itoa(pid), "-f", "/dev/null")
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // outlives this terminal
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}
