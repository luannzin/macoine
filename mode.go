package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// The macOS entry: a GRUB entry that boots Linux into macoine.target, whose
// session runs sway with nothing in it but the VM, full screen on every screen.
// Its command line sets the VM's RAM aside as 1 GiB pages and its CPUs apart
// from Linux's scheduler. Linux's own entry stays the default.
const (
	entryID     = "macoine-macos"
	grubFile    = "/etc/grub.d/42_macoine"
	targetFile  = "/etc/systemd/system/macoine.target"
	sessionFile = "/etc/systemd/system/macoine-session.service"
	gibPages    = "/sys/kernel/mm/hugepages/hugepages-1048576kB/free_hugepages"
	// hostKeepGiB stays with Linux in the macOS entry: the kernel, sway, QEMU
	// beside the guest's RAM (about 0.2 GiB measured), and the GPU memory the
	// guest's work spills out of an iGPU's carve-out into RAM.
	hostKeepGiB = 4
)

// entryMasks are units the macOS entry keeps from starting (systemd.mask= on
// its command line, for that boot alone): timers' jobs and snap refreshes
// would take the two cores Linux keeps, containers its RAM, systemd-oomd kills
// the VM's scope under memory pressure, and power daemons put the CPUs back on
// a saving setting.
var entryMasks = []string{
	"timers.target", "anacron.service", "snapd.service", "snapd.socket",
	"docker.service", "docker.socket", "containerd.service",
	"systemd-oomd.service", "systemd-oomd.socket",
	"auto-cpufreq.service", "power-profiles-daemon.service", "tlp.service",
}

func mode(args []string) error {
	sub := ""
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	switch sub {
	case "install":
		return modeInstall(args)
	case "remove":
		return sudoSelf("system-remove")
	case "boot":
		if err := sudoSelf("system-boot"); err != nil {
			return err
		}
		return restart()
	case "status":
		return modeStatus()
	case "run": // the entry's session runs this
		return modeRun(args)
	case "system-install", "system-remove", "system-boot": // as root, through sudo
		if os.Geteuid() != 0 {
			return fmt.Errorf("mode %s runs as root (macoine mode %s runs it through sudo)", sub, strings.TrimPrefix(sub, "system-"))
		}
		switch sub {
		case "system-install":
			return systemInstall(args)
		case "system-remove":
			return systemRemove()
		}
		return systemBoot()
	}
	return errors.New("mode: install, boot, status or remove")
}

// plan is what the macOS entry gives the VM on this host.
type plan struct {
	MemGiB  int   // guest RAM, all on 1 GiB pages Linux sets aside at boot
	Host    []int // CPUs Linux keeps: the first two cores
	CPUs    []int // host CPUs only the vCPUs run on: all the other cores
	Threads int   // threads a core among them (2 with SMT), 0 where they differ
}

func makePlan(memGiB float64, cores [][]int) plan {
	p := plan{MemGiB: max(int(memGiB)-hostKeepGiB, 4)}
	if len(cores) >= 4 {
		p.Host = slices.Concat(cores[:2]...)
		p.Threads = len(cores[2])
		for _, c := range cores[2:] {
			p.CPUs = append(p.CPUs, c...)
			if len(c) != p.Threads {
				p.Threads = 0
			}
		}
	}
	return p
}

// smp gives the guest the cores and threads of the host CPUs its vCPUs are
// pinned to: vCPUs 2k and 2k+1 are one core's threads in the guest as on the
// host (pinVCPUs pins vCPU i to CPUs[i], siblings adjacent), so macOS's
// scheduler places work as it would on a Mac with Hyper-Threading. QEMU merges
// it into reims-ctl's own -smp.
func (p plan) smp() string {
	if p.Threads < 2 {
		return ""
	}
	return fmt.Sprintf("-smp cores=%d,threads=%d", len(p.CPUs)/p.Threads, p.Threads)
}

func (p plan) vcpus() int {
	if len(p.CPUs) > 0 {
		return len(p.CPUs)
	}
	return max(runtime.NumCPU()-2, 2)
}

// kernelArgs are the macOS entry's additions to Linux's own command line (its
// GRUB script leaves out Linux's crashkernel=, whose RAM goes to macOS too).
// Devices' interrupts go to Linux's CPUs (irqaffinity): left to the default,
// they land on any CPU, the vCPUs' among them.
func (p plan) kernelArgs() string {
	a := []string{"systemd.unit=macoine.target", "hugepagesz=1G", fmt.Sprintf("hugepages=%d", p.MemGiB)}
	if l := cpuList(p.CPUs); l != "" {
		a = append(a, "isolcpus=domain,managed_irq,"+l, "nohz_full="+l, "rcu_nocbs="+l, "irqaffinity="+cpuList(p.Host))
	}
	for _, u := range entryMasks {
		a = append(a, "systemd.mask="+u)
	}
	return strings.Join(a, " ")
}

func modeInstall(args []string) error {
	vm, err := pickVM(args)
	if err != nil {
		return err
	}
	for _, problem := range []string{kvmProblem(), tscProblem()} {
		if problem != "" {
			return errors.New(problem)
		}
	}
	if newestKernel(7, 2) == "" {
		return errors.New("the macOS entry needs Linux 7.2 or later in /boot (Ubuntu 26.04: sudo apt install linux-oem-26.04b)")
	}
	// sway is the session; passt the network (reims-ctl falls back to SLIRP
	// without it); brightnessctl the screen's brightness keys.
	var missing []string
	for _, tool := range []string{"sway", "passt", "brightnessctl"} {
		if _, err := exec.LookPath(tool); err != nil {
			missing = append(missing, tool)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("the macOS entry needs: sudo apt install %s", strings.Join(missing, " "))
	}
	p := makePlan(memInfoGiB("MemTotal:"), cores())
	home, _ := os.UserHomeDir()
	bin := filepath.Join(home, ".local", "bin", "macoine")
	if err := copySelf(bin); err != nil {
		return err
	}
	conf := filepath.Join(home, ".config", "macoine", "sway.conf")
	if err := os.MkdirAll(filepath.Dir(conf), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(conf, []byte(swayConf(bin, vm)), 0o644); err != nil {
		return err
	}
	rememberScreens(screens()...)
	if err := ctlQuiet("show", vm); err != nil { // the entry sets the VM up as it starts it
		return err
	}
	u, err := user.Current()
	if err != nil {
		return err
	}
	if current(systemFiles(u.Username, conf, p.kernelArgs())) {
		fmt.Printf("macOS entry for %s: up to date (%s refreshed; the system files were already right)\n", vm, conf)
		return nil
	}
	fmt.Printf("\nmacOS entry for %s: %d GiB on 1 GiB pages, %d vCPUs on host CPUs %s; Linux keeps the rest.\n"+
		"Kernel command line: %s\nsudo now writes %s, %s and %s, then runs update-grub.\n\n",
		vm, p.MemGiB, p.vcpus(), or(cpuList(p.CPUs), "shared"), p.kernelArgs(), grubFile, targetFile, sessionFile)
	return run("sudo", bin, "mode", "system-install", u.Username, conf, p.kernelArgs())
}

// pickVM is the VM named in args, else the only one there is.
func pickVM(args []string) (string, error) {
	if len(args) > 0 {
		return args[0], nil
	}
	dirs, _ := filepath.Glob(filepath.Join(dataRoot(), "data", "reims-ctl", "vms", "*"))
	if len(dirs) != 1 {
		return "", fmt.Errorf("name the VM: macoine mode install VM (there are %d)", len(dirs))
	}
	return filepath.Base(dirs[0]), nil
}

// copySelf puts this binary where the entry's session finds it.
func copySelf(dst string) error {
	self, err := os.Executable()
	if err != nil || self == dst {
		return err
	}
	b, err := os.ReadFile(self)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(dst+".new", b, 0o755); err != nil {
		return err
	}
	return os.Rename(dst+".new", dst)
}

type sysFile struct {
	path, text string
	perm       os.FileMode
}

// systemFiles are what system-install writes.
func systemFiles(user, swayConf, kernelArgs string) []sysFile {
	return []sysFile{
		{grubFile, grubScript(kernelArgs), 0o755},
		{targetFile, targetUnit, 0o644},
		{sessionFile, sessionUnit(user, swayConf), 0o644},
	}
}

// current is whether each file already holds its text.
func current(files []sysFile) bool {
	for _, f := range files {
		if b, err := os.ReadFile(f.path); err != nil || string(b) != f.text {
			return false
		}
	}
	return true
}

func systemInstall(args []string) error {
	if len(args) != 3 {
		return errors.New("mode system-install USER SWAY_CONF KERNEL_ARGS")
	}
	for _, f := range systemFiles(args[0], args[1], args[2]) {
		if err := os.WriteFile(f.path, []byte(f.text), f.perm); err != nil {
			return err
		}
	}
	if err := run("systemctl", "daemon-reload"); err != nil {
		return err
	}
	if err := run("update-grub"); err != nil {
		return err
	}
	fmt.Println("\nInstalled. The boot menu now shows \"macOS (macoine)\"; macoine mode boot restarts into it once.\n" +
		"macoine mode remove takes it out again.")
	return nil
}

func systemRemove() error {
	for _, f := range []string{grubFile, targetFile, sessionFile} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := run("systemctl", "daemon-reload"); err != nil {
		return err
	}
	if err := run("update-grub"); err != nil {
		return err
	}
	fmt.Println("\nRemoved: the boot menu is Linux's alone again. The VM keeps its settings (macoine ctl set changes them).")
	return nil
}

func systemBoot() error {
	if _, err := os.Stat(grubFile); err != nil {
		return errors.New("no macOS entry: macoine mode install first")
	}
	return run("grub-reboot", entryID)
}

// restart restarts as the user, the way the desktop's own menu does: GNOME asks
// its apps to save their work first, and a root systemctl reboot is refused
// while its session holds that off.
func restart() error {
	fmt.Println("The next boot starts macOS, once; restarting. (Cancel it, and the next restart still does.)")
	if strings.Contains(os.Getenv("XDG_CURRENT_DESKTOP"), "GNOME") {
		if _, err := exec.LookPath("gnome-session-quit"); err == nil {
			return run("gnome-session-quit", "--reboot")
		}
	}
	return run("systemctl", "reboot")
}

func modeStatus() error {
	b, err := os.ReadFile(grubFile)
	if err != nil {
		fmt.Println("macOS entry: not installed (macoine mode install)")
	} else {
		args := ""
		for _, l := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(l, "macoine_args='"); ok {
				args = strings.TrimSuffix(v, "'")
			}
		}
		fmt.Printf("macOS entry: installed (%s)\nits command line adds: %s\n", grubFile, args)
	}
	p := makePlan(memInfoGiB("MemTotal:"), cores())
	fmt.Printf("this host's plan: %d GiB, %d vCPUs on CPUs %s\n", p.MemGiB, p.vcpus(), or(cpuList(p.CPUs), "shared"))
	cmdline, _ := os.ReadFile("/proc/cmdline")
	if strings.Contains(string(cmdline), "systemd.unit=macoine.target") {
		// What Linux has left beside the VM, against the margin hostKeepGiB keeps.
		fmt.Printf("running in the macOS entry: isolated CPUs %s, free 1 GiB pages %s, "+
			"MemAvailable %.1f GiB, GPU memory in use %.1f GiB\n",
			readTrim("/sys/devices/system/cpu/isolated"), readTrim(gibPages),
			memInfoGiB("MemAvailable:"), gttUsedGiB())
	}
	return nil
}

func readTrim(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}

// gttUsedGiB is the GPU memory amdgpu has taken out of RAM (GTT), on every card.
func gttUsedGiB() float64 {
	paths, _ := filepath.Glob("/sys/class/drm/card*/device/mem_info_gtt_used")
	var n float64
	for _, p := range paths {
		v, _ := strconv.ParseFloat(readTrim(p), 64)
		n += v
	}
	return n / (1 << 30)
}

// modeRun is the entry's session: start the VM on a display per screen, pin
// its vCPUs to the isolated CPUs, keep its RAM out of swap, and power off when
// macOS shuts down. A failure is shown with a way back to Linux.
func modeRun(args []string) error {
	if len(args) != 1 {
		return errors.New("mode run VM")
	}
	// reims-ctl gives QEMU a systemd user scope of its own, where protect sets
	// its RAM and CPU priority, only when its caller runs under the user's
	// manager. The entry's session runs outside it, in logind's session scope,
	// so mode run moves into a scope there first, where a trial one shows the
	// manager takes it (else QEMU stays in the session's cgroup, unprotected).
	if os.Getenv("MACOINE_SCOPE") == "" && exec.Command("systemd-run", "--user", "--scope", "--quiet", "true").Run() == nil {
		sr, _ := exec.LookPath("systemd-run")
		self, _ := os.Executable()
		// Returns only where it fails: then the VM starts from here, unscoped.
		_ = syscall.Exec(sr, append([]string{sr, "--user", "--scope", "--quiet", self, "mode", "run"}, args...),
			append(os.Environ(), "MACOINE_SCOPE=1"))
	}
	// QEMU's display count is fixed as it starts, and a screen can come up
	// seconds after sway does: an HDMI one here 2 s later, past a count of
	// Linux's connected screens that missed it. So the entry waits for every
	// screen it has seen; one unplugged since costs the whole wait.
	outs := settleScreens(slices.Concat(rememberScreens(), screens()), 5*time.Second)
	outs = outs[:min(len(outs), 4)]
	if err := placeWindows(outs); err != nil {
		fmt.Fprintln(os.Stderr, "macoine:", err)
	}
	pid, err := startVM(args[0], max(len(outs), 1))
	if err != nil {
		_ = nag("macOS did not start: " + err.Error()).Run()
		return err
	}
	dir := vmDir(args[0])
	resets := 0
	for {
		if _, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); err != nil {
			return run("systemctl", "poweroff")
		}
		rememberScreens(screens()...)
		// OpenCore halts on a critical error, and the screen stays on the
		// firmware's logo: once here, failing to read its own first driver
		// from a disk that read fine the boots before and after. The guest
		// starts over, three times at most.
		b, _ := os.ReadFile(filepath.Join(dir, "logs", "serial.log"))
		if halts := bytes.Count(b, []byte("Halting on critical error")); halts > resets {
			resets++
			if resets > 3 {
				_ = nag("macOS's boot loader (OpenCore) halted 4 times: see the VM's logs/serial.log").Start()
			} else if _, err := qmp(filepath.Join(dir, "qmp.sock"), `{"execute":"system_reset"}`); err != nil {
				fmt.Fprintln(os.Stderr, "macoine: resetting the VM after OpenCore halted:", err)
			}
		}
		time.Sleep(2 * time.Second)
	}
}

// nag shows msg in sway's warning bar, with a way back to Linux.
func nag(msg string) *exec.Cmd {
	return exec.Command("swaynag", "-t", "warning", "-m", msg, "-B", "Restart into Linux", "systemctl reboot")
}

func vmDir(vm string) string { return filepath.Join(dataRoot(), "data", "reims-ctl", "vms", vm) }

// rememberScreens adds names to the screens the entry has seen
// (~/.config/macoine/screens, one a line) and gives them all.
func rememberScreens(names ...string) []string {
	home, _ := os.UserHomeDir()
	path := filepath.Join(home, ".config", "macoine", "screens")
	b, _ := os.ReadFile(path)
	seen := strings.Fields(string(b))
	n := len(seen)
	for _, s := range names {
		if !slices.Contains(seen, s) {
			seen = append(seen, s)
		}
	}
	if len(seen) > n {
		_ = os.WriteFile(path, []byte(strings.Join(seen, "\n")+"\n"), 0o644)
	}
	return seen
}

// settleScreens is sway's screens, the built-in first, once every one in want
// is among them or wait has passed (where swaymsg fails, none).
func settleScreens(want []string, wait time.Duration) []string {
	deadline := time.Now().Add(wait)
	for {
		have, err := swayOutputs()
		missing := slices.ContainsFunc(want, func(s string) bool { return !slices.Contains(have, s) })
		if err != nil || !missing || time.Now().After(deadline) {
			return have
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// swayOutputs is sway's active outputs, the built-in first.
func swayOutputs() ([]string, error) {
	b, err := exec.Command("swaymsg", "-r", "-t", "get_outputs").Output()
	if err != nil {
		return nil, err
	}
	var outputs []struct {
		Name   string `json:"name"`
		Active bool   `json:"active"`
	}
	if err := json.Unmarshal(b, &outputs); err != nil {
		return nil, err
	}
	var names []string
	for _, o := range outputs {
		if o.Active {
			names = append(names, o.Name)
		}
	}
	return builtinFirst(names), nil
}

// placeWindows has sway put display i full screen on screen i as its window
// opens. reims-vgpu titles display 0's window "Reims vGPU" and display i's
// "Reims vGPU (port i)", then a capture hint after " — ". Two rules a window:
// sway 1.11 leaves a window that one rule moves to another screen ("move to
// output X, fullscreen enable") windowed there, and won't move a full-screen one.
func placeWindows(screens []string) error {
	for i, s := range screens {
		crit := `[title="^Reims vGPU( —.*)?$"]`
		if i > 0 {
			crit = fmt.Sprintf(`[title="^Reims vGPU .port %d."]`, i)
		}
		for _, r := range []string{"for_window " + crit + " move to output " + s, "for_window " + crit + " fullscreen enable"} {
			if out, err := exec.Command("swaymsg", r).CombinedOutput(); err != nil {
				return fmt.Errorf("swaymsg %s: %v: %s", r, err, out)
			}
		}
	}
	return nil
}

// startVM sets the VM up for the entry and starts it: its RAM is the 1 GiB
// pages Linux set aside at boot, its vCPUs pinned to the isolated CPUs, sibling
// threads as the guest's topology has them, and displays borderless windows
// (and a window at all: a headless start may have left REIMS_VGPU_WINDOW=0).
// The settings stay; macoine start puts a desktop's back.
func startVM(vm string, displays int) (int, error) {
	pages, _ := strconv.Atoi(readTrim(gibPages))
	if pages < 4 {
		return 0, fmt.Errorf("Linux set aside %d 1 GiB pages for macOS, not the entry's hugepages=", pages)
	}
	p := makePlan(memInfoGiB("MemTotal:"), cores())
	// The isolated CPUs are the plan's where the entry boots the host it was
	// installed on; elsewhere (SMT turned off since) the vCPUs still go on
	// them, in their order, with reims-ctl's flat topology.
	iso, pin, extra := readTrim("/sys/devices/system/cpu/isolated"), p.CPUs, p.smp()
	if iso != cpuList(p.CPUs) {
		pin, extra = nil, ""
		if iso != "" {
			pin = parseCPUList(iso)
		}
	}
	if err := ctlQuiet("set", vm, "--memory", fmt.Sprintf("%dG", pages), "--cpus", strconv.Itoa(or(len(pin), p.vcpus())),
		"--displays", strconv.Itoa(displays), "--borderless", "true", "--extra-args", extra,
		"--env", "REIMS_VGPU_WINDOW="); err != nil {
		return 0, err
	}
	if err := ctlQuiet("start", vm); err != nil {
		return 0, err
	}
	dir := vmDir(vm)
	b, err := os.ReadFile(filepath.Join(dir, "qemu.pid"))
	if err != nil {
		return 0, err
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return 0, err
	}
	if len(pin) > 0 {
		if err := pinVCPUs(filepath.Join(dir, "qmp.sock"), pin); err != nil {
			return pid, fmt.Errorf("pinning the vCPUs: %w", err)
		}
	}
	if err := protect(pid); err != nil {
		fmt.Fprintln(os.Stderr, "macoine: VM RAM and CPU priority not set:", err)
	}
	return pid, nil
}

// pinVCPUs puts vCPU i on cpus[i]: under isolcpus nothing else runs there,
// and a vCPU left unpinned would stay on Linux's housekeeping CPUs.
func pinVCPUs(sock string, cpus []int) error {
	threads, err := vcpuThreads(sock)
	if err != nil {
		return err
	}
	for i, tid := range threads {
		if err := run("taskset", "-pc", strconv.Itoa(cpus[i%len(cpus)]), strconv.Itoa(tid)); err != nil {
			return err
		}
	}
	return nil
}

// vcpuThreads asks QEMU over QMP for each vCPU's thread, by vCPU index.
func vcpuThreads(sock string) ([]int, error) {
	ret, err := qmp(sock, `{"execute":"query-cpus-fast"}`)
	if err != nil {
		return nil, err
	}
	var cpus []struct {
		Index  int `json:"cpu-index"`
		Thread int `json:"thread-id"`
	}
	if err := json.Unmarshal(ret, &cpus); err != nil {
		return nil, err
	}
	sort.Slice(cpus, func(i, j int) bool { return cpus[i].Index < cpus[j].Index })
	threads := make([]int, len(cpus))
	for i, c := range cpus {
		threads[i] = c.Thread
	}
	return threads, nil
}

// qmp runs one command on QEMU's QMP socket and gives what it returns.
func qmp(sock, cmd string) (json.RawMessage, error) {
	var c net.Conn
	var err error
	for range 20 { // QEMU opens its QMP socket as it starts
		if c, err = net.Dial("unix", sock); err == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if err != nil {
		return nil, err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	dec := json.NewDecoder(c)
	var msg map[string]json.RawMessage
	reply := func() error { // the next message that is not an event
		for {
			msg = nil
			if err := dec.Decode(&msg); err != nil {
				return err
			}
			if _, event := msg["event"]; !event {
				return nil
			}
		}
	}
	if err := reply(); err != nil { // the greeting
		return nil, err
	}
	for _, cmd := range []string{`{"execute":"qmp_capabilities"}`, cmd} {
		if _, err := c.Write([]byte(cmd)); err != nil {
			return nil, err
		}
		if err := reply(); err != nil {
			return nil, err
		}
		if e, failed := msg["error"]; failed {
			return nil, fmt.Errorf("QMP: %s", e)
		}
	}
	return msg["return"], nil
}

// protect keeps the VM's RAM out of swap and zram and puts its CPU time before
// the host's other work, on the systemd user scope reims-ctl starts QEMU in.
func protect(pid int) error {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return err
	}
	unit := filepath.Base(strings.TrimSpace(string(b)))
	if !strings.HasSuffix(unit, ".scope") {
		return fmt.Errorf("QEMU runs in no systemd scope (%s)", unit)
	}
	return exec.Command("systemctl", "--user", "set-property", "--runtime", unit,
		"MemorySwapMax=0", "CPUWeight=1000").Run()
}

func run(name string, args ...string) error {
	c := exec.Command(name, args...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Run()
}

func sudoSelf(args ...string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	return run("sudo", append([]string{self, "mode"}, args...)...)
}

// grubScript is /etc/grub.d/42_macoine: at update-grub it adds the entry on the
// newest kernel at 7.2 or later (older ones would need small-page mode, which
// 1 GiB pages are not), with Linux's own arguments but crashkernel=, and shows
// the menu, which Ubuntu hides with one OS.
func grubScript(kernelArgs string) string {
	return strings.NewReplacer("@ARGS@", kernelArgs, "@ID@", entryID).Replace(grubTemplate)
}

const grubTemplate = `#!/bin/sh
# The "macOS (macoine)" boot entry. macoine mode install wrote this file;
# macoine mode remove deletes it.
. /usr/share/grub/grub-mkconfig_lib
macoine_args='@ARGS@'
# Linux's arguments, less the RAM its crash kernel would hold (kdump's).
set -f
linux_args=
for a in ${GRUB_CMDLINE_LINUX} ${GRUB_CMDLINE_LINUX_DEFAULT}; do
	case $a in crashkernel=*) ;; *) linux_args="$linux_args $a" ;; esac
done
set +f
kernel=
for k in $(ls /boot/vmlinuz-* 2>/dev/null | sort -V); do
	v=${k#/boot/vmlinuz-}
	major=${v%%.*}
	rest=${v#*.}
	minor=${rest%%[!0-9]*}
	if [ "$major" -gt 7 ] || { [ "$major" -eq 7 ] && [ "$minor" -ge 2 ]; }; then
		if [ -e "/boot/initrd.img-$v" ]; then kernel=$k; initrd=/boot/initrd.img-$v; fi
	fi
done
[ -n "$kernel" ] || exit 0
echo "Found macOS (macoine) on $kernel" >&2
root=${GRUB_DEVICE_UUID:+UUID=$GRUB_DEVICE_UUID}
cat <<EOF
menuentry 'macOS (macoine)' --class macos --id @ID@ {
	search --no-floppy --fs-uuid --set=root ${GRUB_DEVICE_BOOT_UUID}
	linux $(make_system_path_relative_to_its_root "$kernel") root=${root:-$GRUB_DEVICE} ro${linux_args} $macoine_args
	initrd $(make_system_path_relative_to_its_root "$initrd")
}
set timeout_style=menu
if [ "\${timeout}" = 0 ]; then set timeout=5; fi
EOF
`

const targetUnit = `[Unit]
Description=macOS full screen (macoine)
Requires=multi-user.target macoine-session.service
After=multi-user.target
Conflicts=rescue.service rescue.target
AllowIsolate=yes
`

// sessionUnit logs user in on tty1 and runs sway there, as a display manager
// would. First, as root: the CPUs on the performance governor and energy
// preference, and the GPU on its full-screen 3D profile, which raises its
// clocks fast and still lowers them idle (a GPU pinned at its top clocks takes
// an APU's power from its CPU cores). Nothing puts them back: the entry always
// ends in a power-off or a restart. The kernel's OOM killer takes other
// processes before sway and the VM it starts.
//
// sway needs the GPU to itself, and twice here a boot's sway found it taken
// ("Could not take device: Device or resource busy") with the splash's quit
// just done: so the splash is told to let go of the screen first, as display
// managers do, and given 5 s to exit. A sway that fails anyway is started
// again; one that fails 5 times in a minute restarts the PC, into Linux, in
// place of leaving the splash's last frame on the screen.
func sessionUnit(user, swayConf string) string {
	return fmt.Sprintf(`[Unit]
Description=macOS session (macoine)
After=systemd-user-sessions.service plymouth-quit-wait.service getty@tty1.service
Conflicts=getty@tty1.service
StartLimitIntervalSec=60
StartLimitBurst=5
StartLimitAction=reboot

[Service]
Restart=on-failure
RestartSec=1
User=%s
PAMName=login
TTYPath=/dev/tty1
TTYReset=yes
TTYVHangup=yes
TTYVTDisallocate=yes
StandardInput=tty-fail
StandardOutput=journal
StandardError=journal
UtmpIdentifier=tty1
UtmpMode=user
Environment=XDG_SESSION_TYPE=wayland XDG_CURRENT_DESKTOP=sway
OOMScoreAdjust=-500
ExecStartPre=+-/bin/sh -c 'plymouth deactivate 2>/dev/null; for i in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do pidof plymouthd >/dev/null || exit 0; sleep 0.25; done'
ExecStartPre=+-/bin/sh -c 'for p in /sys/devices/system/cpu/cpufreq/policy*; do echo performance > "$$p/scaling_governor"; echo performance > "$$p/energy_performance_preference"; done 2>/dev/null'
ExecStartPre=+-/bin/sh -c 'for d in /sys/class/drm/card*/device; do [ -e "$$d/pp_power_profile_mode" ] || continue; echo manual > "$$d/power_dpm_force_performance_level" && echo 1 > "$$d/pp_power_profile_mode" || echo auto > "$$d/power_dpm_force_performance_level"; done 2>/dev/null'
ExecStart=/usr/bin/sway -c %s
`, user, swayConf)
}

// swayConf starts the VM; mode run places its windows on the screens sway has.
func swayConf(bin, vm string) string {
	var b strings.Builder
	b.WriteString(`# The macOS entry's session: macOS full screen on every screen, nothing else.
# macoine mode install wrote this file.
default_border none
default_floating_border none
output * bg #000000 solid_color
# Emergency exit: restart, into Linux (the boot menu's default).
bindsym --locked Ctrl+Alt+Shift+BackSpace exec systemctl reboot
# The laptop's Fn keys work the host's speakers and screen, as on a Mac.
bindsym --locked XF86AudioRaiseVolume exec wpctl set-volume -l 1.0 @DEFAULT_AUDIO_SINK@ 5%+
bindsym --locked XF86AudioLowerVolume exec wpctl set-volume @DEFAULT_AUDIO_SINK@ 5%-
bindsym --locked XF86AudioMute exec wpctl set-mute @DEFAULT_AUDIO_SINK@ toggle
bindsym --locked XF86AudioMicMute exec wpctl set-mute @DEFAULT_AUDIO_SOURCE@ toggle
bindsym --locked XF86MonBrightnessUp exec brightnessctl set 5%+
bindsym --locked XF86MonBrightnessDown exec brightnessctl set 5%-
`)
	fmt.Fprintf(&b, "exec %s mode run %s\n", bin, vm)
	return b.String()
}
