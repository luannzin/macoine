// Command macoine runs macOS as a boot entry beside Linux: a "macOS" entry in
// GRUB boots a Linux that only runs a reims-vgpu macOS VM, tuned for it and full
// screen on every screen. Linux's own entry stays as it was.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

const usage = `macoine: macOS as a boot entry beside Linux

  macoine                 reims-ctl's interface: create, start and edit VMs
  macoine ctl ARGS...     any reims-ctl command (macoine ctl help)
  macoine doctor          check this host
  macoine mode install    add the "macOS" boot entry, tuned for this host
  macoine mode boot       restart into macOS once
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
