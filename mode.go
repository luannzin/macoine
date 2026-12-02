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
// Its command line sets the VM's CPUs apart from Linux's scheduler and, with
// --pages 1g, the VM's RAM aside as 1 GiB pages. Linux's own entry stays the
// default, until mode default macos.
const (
	entryID     = "macoine-macos"
	grubFile    = "/etc/grub.d/42_macoine"
	targetFile  = "/etc/systemd/system/macoine.target"
	sessionFile = "/etc/systemd/system/macoine-session.service"
	// linuxFile restarts into Linux once, whatever the menu's default is, and
	// polkitFile lets the entry's user start it with no password: the entry's
	// way back (its key and its failure dialog) even where macOS is the default.
	linuxFile  = "/etc/systemd/system/macoine-linux.service"
	polkitFile = "/etc/polkit-1/rules.d/49-macoine.rules"
	gibPages   = "/sys/kernel/mm/hugepages/hugepages-1048576kB/free_hugepages"
)

// hostKeepGiB is what stays with Linux in the macOS entry: the kernel, sway,
// QEMU beside the guest's RAM (about 0.2 GiB measured), and the GPU memory the
// guest's work takes. 4 GiB where the GPU has 2 GiB or more of memory of its
// own (an iGPU's carve-out, 4 GiB on the laptop, holds most of it); 5 GiB
// below that, where it comes out of RAM as GTT: reims-vgpu alone lets its
// IOSurface caches grow to half the memory the GPU shares with the CPU (2.4 GiB
// on a 16 GB desktop with a 512 MiB carve-out). A first value, not yet measured
// under the guest's heaviest use (scripts/measure-host.sh).
func hostKeepGiB(gpuOwnBytes uint64) int {
	if gpuOwnBytes >= 2<<30 {
		return 4
	}
	return 5
}

// gpuOwnBytes is the memory amdgpu's GPUs have of their own (an iGPU's
// carve-out, a card's VRAM), 0 where no amdgpu GPU says.
func gpuOwnBytes() uint64 {
	paths, _ := filepath.Glob("/sys/class/drm/card*/device/mem_info_vram_total")
	var n uint64
	for _, p := range paths {
		v, _ := strconv.ParseUint(readTrim(p), 10, 64)
		n += v
	}
	return n
}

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
	case "default":
		if len(args) != 1 || (args[0] != "macos" && args[0] != "linux") {
			return errors.New("mode default macos|linux")
		}
		return sudoSelf("system-default", args[0])
	case "status":
		return modeStatus()
	case "run": // the entry's session runs this
		return modeRun(args)
	case "tool": // the entry's Wi-Fi and Bluetooth keys run this
		return modeTool(args)
	case "system-install", "system-remove", "system-boot", "system-default": // as root, through sudo
		if os.Geteuid() != 0 {
			return fmt.Errorf("mode %s runs as root (macoine mode %s runs it through sudo)", sub, strings.TrimPrefix(sub, "system-"))
		}
		switch sub {
		case "system-install":
			return systemInstall(args)
		case "system-remove":
			return systemRemove()
		case "system-default":
			return systemDefault(args)
		}
		return systemBoot()
	}
	return errors.New("mode: install, boot, default, status or remove")
}

// plan is what the macOS entry gives the VM on this host.
type plan struct {
	MemGiB int // guest RAM
	// GiBPages: the guest's RAM is 1 GiB pages Linux sets aside at boot (one
	// TLB entry a GiB, but reims-vgpu then copies every IOSurface for the GPU:
	// it maps them in place only from RAM in pages of the host's size; the
	// lock screen's 4K video took 5.2 ms of CPU copy a frame, 20.8 ms at most,
	// on the laptop). Without, the default, a memfd QEMU puts on 2 MiB
	// transparent huge pages as it starts, where a fresh boot's free memory has
	// them to give.
	GiBPages bool
	Host     []int // CPUs Linux keeps: the first two cores
	CPUs     []int // host CPUs only the vCPUs run on: all the other cores
	Threads  int   // threads a core among them (2 with SMT), 0 where they differ
}

func makePlan(memGiB float64, cores [][]int, keepGiB int) plan {
	p := plan{MemGiB: max(int(memGiB)-keepGiB, 4)}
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

func (p plan) pages() string {
	if p.GiBPages {
		return "1 GiB"
	}
	return "2 MiB transparent huge"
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
	a := []string{"systemd.unit=macoine.target"}
	if p.GiBPages {
		a = append(a, "hugepagesz=1G", fmt.Sprintf("hugepages=%d", p.MemGiB))
	}
	if l := cpuList(p.CPUs); l != "" {
		a = append(a, "isolcpus=domain,managed_irq,"+l, "nohz_full="+l, "rcu_nocbs="+l, "irqaffinity="+cpuList(p.Host))
	}
	for _, u := range entryMasks {
		a = append(a, "systemd.mask="+u)
	}
	return strings.Join(a, " ")
}

func modeInstall(args []string) error {
	gib := false
	if len(args) >= 2 && args[0] == "--pages" {
		switch args[1] {
		case "1g":
			gib = true
		case "thp":
		default:
			return fmt.Errorf("--pages: 1g or thp, not %q", args[1])
		}
		args = args[2:]
	}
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
	// without it); brightnessctl the screen's brightness keys; XWayland the
	// VM's windows where sway has no fifo-v1 (Debian 13's 1.10), on which SDL
	// 3.4 opens them through X11; foot the terminal of mode tool's Wi-Fi.
	var missing []string
	for tool, pkg := range map[string]string{"sway": "sway", "passt": "passt", "brightnessctl": "brightnessctl", "Xwayland": "xwayland", "foot": "foot"} {
		if _, err := exec.LookPath(tool); err != nil {
			missing = append(missing, pkg)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		return fmt.Errorf("the macOS entry needs: sudo apt install %s", strings.Join(missing, " "))
	}
	p := makePlan(memInfoGiB("MemTotal:"), cores(), hostKeepGiB(gpuOwnBytes()))
	p.GiBPages = gib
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
	fmt.Printf("\nmacOS entry for %s: %d GiB on %s pages, %d vCPUs on host CPUs %s; Linux keeps the rest.\n"+
		"Kernel command line: %s\nsudo now writes %s, %s, %s, %s and %s, then runs update-grub.\n\n",
		vm, p.MemGiB, p.pages(), p.vcpus(), or(cpuList(p.CPUs), "shared"), p.kernelArgs(),
		grubFile, targetFile, sessionFile, linuxFile, polkitFile)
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
		{linuxFile, linuxUnit, 0o644},
		{polkitFile, polkitRule(user), 0o644},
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
	if b, err := os.ReadFile(defaultGrub); err == nil {
		if _, changed := savedDefault(string(b)); !changed {
			_ = run("grub-set-default", "0") // Linux, should macOS have been the default
		}
	}
	for _, f := range []string{grubFile, targetFile, sessionFile, linuxFile, polkitFile} {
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

const defaultGrub = "/etc/default/grub"

// systemDefault makes the boot menu's default macOS or Linux, at every boot
// from now on (the menu still shows, and still offers the other). GRUB keeps
// a default it can change only at GRUB_DEFAULT=saved: the first time, the
// line becomes that (the file as it was stays beside it, .macoine-bak), and
// Linux's entry, the menu's first, stays the saved default until macos.
func systemDefault(args []string) error {
	if len(args) != 1 {
		return errors.New("mode system-default macos|linux")
	}
	b, err := os.ReadFile(defaultGrub)
	if err != nil {
		return err
	}
	if text, changed := savedDefault(string(b)); changed {
		if _, err := os.Stat(defaultGrub + ".macoine-bak"); errors.Is(err, os.ErrNotExist) {
			if err := os.WriteFile(defaultGrub+".macoine-bak", b, 0o644); err != nil {
				return err
			}
		}
		if err := os.WriteFile(defaultGrub, []byte(text), 0o644); err != nil {
			return err
		}
		if err := run("update-grub"); err != nil {
			return err
		}
	}
	entry := "0"
	if args[0] == "macos" {
		if _, err := os.Stat(grubFile); err != nil {
			return errors.New("no macOS entry: macoine mode install first")
		}
		entry = entryID
	}
	if err := run("grub-set-default", entry); err != nil {
		return err
	}
	fmt.Printf("The boot menu's default is now %s; the menu still shows for 5 seconds with the other.\n", map[string]string{"macos": "macOS", "linux": "Linux"}[args[0]])
	return nil
}

// savedDefault turns /etc/default/grub's GRUB_DEFAULT line to saved, and
// says whether it changed anything; a file with no such line gets one.
func savedDefault(text string) (string, bool) {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "GRUB_DEFAULT=") {
			if strings.TrimSpace(l) == "GRUB_DEFAULT=saved" {
				return text, false
			}
			lines[i] = "GRUB_DEFAULT=saved"
			return strings.Join(lines, "\n"), true
		}
	}
	return "GRUB_DEFAULT=saved\n" + text, true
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
	p := makePlan(memInfoGiB("MemTotal:"), cores(), hostKeepGiB(gpuOwnBytes()))
	fmt.Printf("this host's plan: %d GiB, %d vCPUs on CPUs %s\n", p.MemGiB, p.vcpus(), or(cpuList(p.CPUs), "shared"))
	cmdline, _ := os.ReadFile("/proc/cmdline")
	if strings.Contains(string(cmdline), "systemd.unit=macoine.target") {
		// What Linux has left beside the VM, against the margin hostKeepGiB keeps.
		fmt.Printf("running in the macOS entry: isolated CPUs %s, free 1 GiB pages %s, "+
			"MemAvailable %.1f GiB, GPU memory in use %.1f GiB, shmem on 2 MiB pages %.1f GiB\n",
			readTrim("/sys/devices/system/cpu/isolated"), or(readTrim(gibPages), "0"),
			memInfoGiB("MemAvailable:"), gttUsedGiB(), memInfoGiB("ShmemHugePages:"))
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
	displays := max(len(outs), 1)
	traceFirstStart(args[0], displays)
	pid, err := startWithRetries(args[0], displays)
	if err != nil {
		note := exec.Command("swaynag", "-t", "warning", "-m", "macOS did not start. Writing a report, about a minute: a window may open and close.")
		_ = note.Start()
		if dir := failureReport(args[0], err); dir != "" {
			err = fmt.Errorf("(report in %s) %w", dir, err)
		}
		if note.Process != nil {
			_ = note.Process.Kill()
			_, _ = note.Process.Wait()
		}
		_ = nag("macOS did not start: " + err.Error()).Run()
		return err
	}
	dir := vmDir(args[0])
	resets, stalls, began := 0, 0, time.Now()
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
		// The firmware stopped once before OpenCore, after a forced power-off: its
		// TianoCore logo stayed, and the serial log held its own output but none of
		// OpenCore's, whose "EB|" lines came within seconds of every other start.
		// That gets a reset too, 45 s on, three times at most.
		if beforeOpenCore(b) && stalls < 3 && time.Since(began) > 45*time.Second {
			stalls, began = stalls+1, time.Now()
			if _, err := qmp(filepath.Join(dir, "qmp.sock"), `{"execute":"system_reset"}`); err != nil {
				fmt.Fprintln(os.Stderr, "macoine: resetting the VM stuck before OpenCore:", err)
			}
		}
		time.Sleep(2 * time.Second)
	}
}

// beforeOpenCore says whether a VM's serial log shows the firmware's output and none of
// OpenCore's: a log with logs off, empty, says nothing.
func beforeOpenCore(serial []byte) bool {
	return len(serial) > 0 && !bytes.Contains(serial, []byte("EB|"))
}

// attemptsLog is where the entry's starts of this boot say how each went.
func attemptsLog() string { return filepath.Join(dataRoot(), "entry-attempts.log") }

func logAttempt(format string, a ...any) {
	f, err := os.OpenFile(attemptsLog(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	up := strings.Fields(readTrim("/proc/uptime"))
	fmt.Fprintf(f, "%s up %ss: %s\n", time.Now().Format("2006-01-02 15:04:05.000"), or(strings.Join(up[:min(len(up), 1)], ""), "?"), fmt.Sprintf(format, a...))
}

// startWithRetries starts the VM as the entry does, and where that fails,
// once more 3 s later, then by QEMU's own command outside reims-ctl's start
// (startDirect). On the 16 GB desktop the entry's first start, seconds into
// the boot, ended in "rvg_graphics_device_create: invalid argument" three
// boots of three, and the same command started 2 s later, run directly
// (README, "Set here and not measured yet"): which of the two it takes says
// whether the time or
// reims-ctl's launch is what the first start trips on. Each try goes to
// attemptsLog.
func startWithRetries(vm string, displays int) (int, error) {
	var errs []string
	for i, direct := range []bool{false, false, true} {
		if i > 0 {
			time.Sleep(3 * time.Second)
		}
		how := map[bool]string{false: "reims-ctl start", true: "QEMU's command, directly"}[direct]
		pid, err := startVM(vm, displays, direct)
		if err == nil {
			logAttempt("try %d (%s): started, pid %d", i+1, how, pid)
			return pid, nil
		}
		last := strings.TrimSpace(err.Error())
		if j := strings.LastIndex(last, "\n"); j >= 0 {
			last = last[j+1:]
		}
		logAttempt("try %d (%s): failed: %s", i+1, how, last)
		errs = append(errs, err.Error())
		if pid != 0 { // started, and what came after (pinning) failed: no second VM
			return pid, err
		}
	}
	return 0, errors.New(errs[len(errs)-1])
}

// startDirect starts the VM by the command reims-ctl prints for it, in the
// scope reims-ctl would give it and a session of its own, its output at the
// end of the VM's log; an error where QEMU is not running 4 s on.
func startDirect(vm, dir string) error {
	c := ctlCommand("command", vm)
	c.Stdin, c.Stdout, c.Stderr = nil, nil, nil
	script, err := c.Output()
	if err != nil {
		return fmt.Errorf("reims-ctl command: %w", err)
	}
	path := filepath.Join(dir, "qemu-direct.sh")
	if err := os.WriteFile(path, script, 0o755); err != nil {
		return err
	}
	log, err := os.OpenFile(filepath.Join(dir, "logs", "qemu.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer log.Close()
	fmt.Fprintf(log, "\nmacoine started %s directly at %s\n", vm, time.Now().Format(time.RFC3339))
	q := exec.Command("systemd-run", "--user", "--scope", "--quiet", "--collect", "--unit=reims-ctl-"+vm+".scope", "--", "sh", path)
	q.Stdout, q.Stderr = log, log
	q.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := q.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- q.Wait() }()
	select {
	case err := <-exited:
		return fmt.Errorf("QEMU exited at once (%v): see the end of %s", err, log.Name())
	case <-time.After(4 * time.Second):
		return nil
	}
}

// traceFirstStart, where the file trace-next-start is in the data root (it
// is taken away first: once), runs the boot's first start under strace, with
// -snapshot so it writes nothing to the VM's disks, and ends it after 25 s
// whether it failed or the guest began to boot: the system calls of the start
// that fails, where a later one does not. Its files go to entry-failures.
func traceFirstStart(vm string, displays int) {
	flag := filepath.Join(dataRoot(), "trace-next-start")
	if os.Remove(flag) != nil {
		return
	}
	strace, err := exec.LookPath("strace")
	if err != nil {
		return
	}
	dir := filepath.Join(dataRoot(), "entry-failures", time.Now().Format("20060102-150405")+"-first-start")
	if os.MkdirAll(dir, 0o755) != nil {
		return
	}
	p := makePlan(memInfoGiB("MemTotal:"), cores(), hostKeepGiB(gpuOwnBytes()))
	if err := ctlQuiet(append([]string{"set", vm, "--memory", fmt.Sprintf("%dG", p.MemGiB), "--cpus", strconv.Itoa(p.vcpus()),
		"--displays", strconv.Itoa(displays), "--borderless", "true", "--extra-args", strings.TrimSpace(p.smp() + " -snapshot"),
		"--env", "REIMS_VGPU_WINDOW=", "--env", "SDL_VIDEODRIVER="}, videoEnv()...)...); err != nil {
		logAttempt("traced first start: not set up: %v", err)
		return
	}
	c := ctlCommand("start", vm)
	args := append([]string{"-k", "5", "20", strace, "--kill-on-exit", "-f", "-tt", "-s", "300",
		"-e", "trace=!futex,ppoll,poll,epoll_wait,clock_nanosleep,sched_yield",
		"-o", filepath.Join(dir, "strace.txt"), c.Path}, c.Args[1:]...)
	t := exec.Command("timeout", args...)
	t.Env = c.Env
	began := time.Now()
	out, err := t.CombinedOutput()
	_ = os.WriteFile(filepath.Join(dir, "reims-ctl-output.txt"), out, 0o644)
	if b, e := os.ReadFile(filepath.Join(dataRoot(), "data", "reims-ctl", "vms", vm, "logs", "qemu.log")); e == nil {
		_ = os.WriteFile(filepath.Join(dir, "qemu.log"), b, 0o644)
	}
	logAttempt("traced first start (-snapshot, ended after 25 s at most, strace taking no SIGTERM): %s after %.1f s; files in %s",
		or(errText(err), "exit 0"), time.Since(began).Seconds(), dir)
	// QEMU is gone with strace; its scope may take a moment to go.
	time.Sleep(2 * time.Second)
}

// failureReport keeps what a failed start in the entry leaves to read back in
// Linux, in a directory it answers ("" where it made none): the error, the
// kernel's command line, the session's environment, limits and devices, and,
// where strace is installed, the system calls of one more start of the VM's
// QEMU (its command as reims-ctl prints it), which names the call that failed
// where the library's own log says nothing. That start ends by itself as the
// first did, or after 30 s.
func failureReport(vm string, cause error) string {
	dir := filepath.Join(dataRoot(), "entry-failures", time.Now().Format("20060102-150405"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	_ = os.WriteFile(filepath.Join(dir, "error.txt"), []byte(cause.Error()+"\n"), 0o644)
	state := `cat /proc/cmdline; echo; env | sort; echo; ulimit -a; echo; id; echo
grep -E "Cpus_allowed_list|Mems_allowed_list" /proc/self/status; cat /proc/self/cgroup; echo
ls -la /dev/kvm /dev/udmabuf /dev/dri/ 2>&1; getfacl -p /dev/kvm /dev/udmabuf 2>&1; echo
loginctl show-session "$XDG_SESSION_ID" 2>&1; echo
grep -E "MemTotal|MemFree|MemAvailable|Shmem|HugePages|Hugepagesize" /proc/meminfo
cat /sys/kernel/mm/transparent_hugepage/shmem_enabled /sys/devices/system/cpu/isolated /sys/devices/system/cpu/nohz_full 2>&1`
	if out, err := exec.Command("sh", "-c", state).CombinedOutput(); err == nil || len(out) > 0 {
		_ = os.WriteFile(filepath.Join(dir, "state.txt"), out, 0o644)
	}
	strace, err := exec.LookPath("strace")
	if err != nil {
		return dir
	}
	c := ctlCommand("command", vm)
	c.Stdin, c.Stdout, c.Stderr = nil, nil, nil
	script, err := c.Output()
	if err != nil {
		return dir
	}
	path := filepath.Join(dir, "qemu.sh")
	if err := os.WriteFile(path, script, 0o755); err != nil {
		return dir
	}
	// --kill-on-exit: QEMU ends with strace, where it started after all.
	t := exec.Command("timeout", "-k", "5", "30", strace, "--kill-on-exit", "-f", "-tt", "-s", "300",
		"-e", "trace=!futex,ppoll,poll,epoll_wait,clock_nanosleep,sched_yield",
		"-o", filepath.Join(dir, "strace.txt"), "sh", path)
	began := time.Now()
	out, err := t.CombinedOutput()
	_ = os.WriteFile(filepath.Join(dir, "qemu-output.txt"), out, 0o644)
	summary := fmt.Sprintf("traced start: %s after %.1f s\n", or(errText(err), "exit 0"), time.Since(began).Seconds())
	// One more start with the guest's RAM a private mapping, which the GPU
	// device leaves out of its memory map (it then copies IOSurfaces), and
	// -snapshot, so nothing it writes reaches the disks: it runs until the
	// timeout ends it where the device is made without the map, which says
	// whether the map is what the first start's device refused.
	if alt := strings.Replace(string(script), "share=on,", "share=off,", 1); alt != string(script) {
		alt = strings.TrimRight(alt, "\n") + " \\\n  -snapshot\n"
		altPath := filepath.Join(dir, "qemu-nomap.sh")
		if os.WriteFile(altPath, []byte(alt), 0o755) == nil {
			began = time.Now()
			out, err = exec.Command("timeout", "-k", "5", "25", "sh", altPath).CombinedOutput()
			_ = os.WriteFile(filepath.Join(dir, "qemu-nomap-output.txt"), out, 0o644)
			summary += fmt.Sprintf("start without the memory map: %s after %.1f s (exit status 124: it ran until the timeout)\n",
				or(errText(err), "exit 0"), time.Since(began).Seconds())
		}
	}
	_ = os.WriteFile(filepath.Join(dir, "summary.txt"), []byte(summary), 0o644)
	return dir
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// nag shows msg in sway's warning bar, with a way back to Linux.
func nag(msg string) *exec.Cmd {
	return exec.Command("swaynag", "-t", "warning", "-m", msg, "-B", "Restart into Linux", toLinux)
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

// modeTool opens Linux's Wi-Fi or Bluetooth settings over macOS, for the
// entry's Ctrl+Alt+Shift+W and +B: the VM has no radio of its own, and macOS's
// network and sound go through Linux's. It turns the radio on first, with no
// password: NetworkManager lets the seat's user, and /dev/rfkill is theirs.
func modeTool(args []string) error {
	var c *exec.Cmd
	switch strings.Join(args, " ") {
	case "wifi":
		_ = exec.Command("nmcli", "radio", "wifi", "on").Run()
		c = exec.Command("foot", "--app-id=macoine-tool", "nmtui", "connect")
	case "bluetooth":
		_ = exec.Command("rfkill", "unblock", "bluetooth").Run()
		c = exec.Command("blueman-manager")
		if _, err := exec.LookPath("blueman-manager"); err != nil {
			c = exec.Command("foot", "--app-id=macoine-tool", "bluetoothctl")
		}
	default:
		return errors.New("mode tool wifi|bluetooth")
	}
	return overMacOS(c.Run)
}

// overMacOS runs run with the macOS display in focus out of full screen but at
// its size (tiled, alone on its screen: macOS sees no change), so a tool's
// window floats over it while macOS runs on; every macOS display is full
// screen again after. Where the focus is not on a macOS display (a tool's key
// pressed again), nothing leaves full screen.
func overMacOS(run func() error) error {
	_ = exec.Command("swaymsg", `[con_id=__focused__ title="^Reims vGPU"] fullscreen disable, floating disable`).Run()
	defer func() { _ = exec.Command("swaymsg", `[title="^Reims vGPU"] fullscreen enable`).Run() }()
	return run()
}

// startVM sets the VM up for the entry and starts it: its RAM is the 1 GiB
// pages Linux set aside at boot, its vCPUs pinned to the isolated CPUs, sibling
// threads as the guest's topology has them, and displays borderless windows
// (and a window at all: a headless start may have left REIMS_VGPU_WINDOW=0).
// The settings stay; macoine start puts a desktop's back.
func startVM(vm string, displays int, direct bool) (int, error) {
	p := makePlan(memInfoGiB("MemTotal:"), cores(), hostKeepGiB(gpuOwnBytes()))
	mem := p.MemGiB // on transparent huge pages, where the entry sets no 1 GiB ones aside
	if cmdline, _ := os.ReadFile("/proc/cmdline"); strings.Contains(string(cmdline), "hugepagesz=1G") {
		pages, _ := strconv.Atoi(readTrim(gibPages))
		if pages < 4 {
			return 0, fmt.Errorf("Linux set aside %d 1 GiB pages for macOS, not the entry's hugepages=", pages)
		}
		mem = pages
	}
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
	// SDL_VIDEODRIVER cleared: a desktop's x11 (macoine start on GNOME) is
	// not sway's; SDL picks there.
	if err := ctlQuiet(append([]string{"set", vm, "--memory", fmt.Sprintf("%dG", mem), "--cpus", strconv.Itoa(or(len(pin), p.vcpus())),
		"--displays", strconv.Itoa(displays), "--borderless", "true", "--extra-args", extra,
		"--env", "REIMS_VGPU_WINDOW=", "--env", "SDL_VIDEODRIVER="}, videoEnv()...)...); err != nil {
		return 0, err
	}
	dir := vmDir(vm)
	if direct {
		if err := startDirect(vm, dir); err != nil {
			return 0, err
		}
	} else if err := ctlQuiet("start", vm); err != nil {
		return 0, err
	}
	pid, err := vmPID(vm)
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
// ends in a power-off or a restart. Shmem goes on transparent huge pages where
// a mapping asks (QEMU's guest RAM, by MADV_HUGEPAGE), so its prealloc faults
// take 2 MiB pages and khugepaged collapses what they missed, and memory is
// compacted before the VM starts; for that boot alone. The kernel's OOM killer
// takes other processes before sway and the VM it starts.
//
// sway needs the GPU to itself, and twice here a boot's sway found it taken
// ("Could not take device: Device or resource busy") with the splash's quit
// just done: so the splash is told to let go of the screen first, as display
// managers do, and given 5 s to exit. A sway that fails anyway is started
// again; one that fails 5 times in a minute restarts the PC into Linux through
// linuxFile's unit, in place of leaving the splash's last frame on the screen.
// Not StartLimitAction=reboot: with macOS the menu's default, that restart
// would come back here. RestartMode=direct (systemd 254) keeps the restarts
// short of OnFailure=; only the start limit's failure reaches it.
func sessionUnit(user, swayConf string) string {
	return fmt.Sprintf(`[Unit]
Description=macOS session (macoine)
After=systemd-user-sessions.service plymouth-quit-wait.service getty@tty1.service
Conflicts=getty@tty1.service
StartLimitIntervalSec=60
StartLimitBurst=5
OnFailure=macoine-linux.service

[Service]
Restart=on-failure
RestartMode=direct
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
ExecStartPre=+-/bin/sh -c 'echo advise > /sys/kernel/mm/transparent_hugepage/shmem_enabled; echo 1 > /proc/sys/vm/compact_memory'
ExecStartPre=+-/bin/sh -c 'for d in /sys/class/drm/card*/device; do [ -e "$$d/pp_power_profile_mode" ] || continue; echo manual > "$$d/power_dpm_force_performance_level" && echo 1 > "$$d/pp_power_profile_mode" || echo auto > "$$d/power_dpm_force_performance_level"; done 2>/dev/null'
ExecStart=/usr/bin/sway -c %s
`, user, swayConf)
}

// toLinux restarts into Linux, the boot menu's first entry, once: through
// linuxFile's unit, else (an entry installed before it) a plain restart.
const toLinux = "systemctl start --no-block macoine-linux.service || systemctl reboot"

const linuxUnit = `[Unit]
Description=Restart into Linux once (macoine)

[Service]
Type=oneshot
ExecStart=-/usr/sbin/grub-reboot 0
ExecStart=/usr/bin/systemctl reboot
`

// polkitRule lets user start linuxFile's unit, and only that, with no password.
func polkitRule(user string) string {
	return fmt.Sprintf(`// macoine mode install wrote this file; macoine mode remove deletes it.
// The macOS entry's way back to Linux, for %[1]s: start macoine-linux.service.
polkit.addRule(function(action, subject) {
	if (action.id == "org.freedesktop.systemd1.manage-units" &&
	    action.lookup("unit") == "macoine-linux.service" &&
	    action.lookup("verb") == "start" &&
	    subject.user == %[1]q) {
		return polkit.Result.YES;
	}
});
`, user)
}

// swayConf starts the VM; mode run places its windows on the screens sway has.
func swayConf(bin, vm string) string {
	var b strings.Builder
	b.WriteString(`# The macOS entry's session: macOS full screen on every screen, nothing else.
# macoine mode install wrote this file.
default_border none
default_floating_border none
output * bg #000000 solid_color
# Emergency exit: restart into Linux, once, whatever the boot menu's default.
bindsym --locked Ctrl+Alt+Shift+BackSpace exec ` + toLinux + `
# The laptop's Fn keys work the host's speakers and screen, as on a Mac.
bindsym --locked XF86AudioRaiseVolume exec wpctl set-volume -l 1.0 @DEFAULT_AUDIO_SINK@ 5%+
bindsym --locked XF86AudioLowerVolume exec wpctl set-volume @DEFAULT_AUDIO_SINK@ 5%-
bindsym --locked XF86AudioMute exec wpctl set-mute @DEFAULT_AUDIO_SINK@ toggle
bindsym --locked XF86AudioMicMute exec wpctl set-mute @DEFAULT_AUDIO_SOURCE@ toggle
bindsym --locked XF86MonBrightnessUp exec brightnessctl set 5%+
bindsym --locked XF86MonBrightnessDown exec brightnessctl set 5%-
# Linux's Wi-Fi and Bluetooth, which carry macOS's network and sound: a window
# over macOS, which keeps running.
for_window [app_id="^(macoine-tool|blueman-manager)$"] floating enable, resize set 1000 700, move position center
`)
	fmt.Fprintf(&b, "bindsym Ctrl+Alt+Shift+w exec %s mode tool wifi\n", bin)
	fmt.Fprintf(&b, "bindsym Ctrl+Alt+Shift+b exec %s mode tool bluetooth\n", bin)
	fmt.Fprintf(&b, "exec %s mode run %s\n", bin, vm)
	return b.String()
}
