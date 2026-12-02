package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// This laptop: 28083064 kB (26.8 GiB), 8 cores of 2 threads numbered 2k, 2k+1.
func TestPlanOfAnEightCoreLaptop(t *testing.T) {
	var cs [][]int
	for k := range 8 {
		cs = append(cs, []int{2 * k, 2*k + 1})
	}
	p := makePlan(28083064.0/(1<<20), cs, hostKeepGiB(4<<30))
	if p.MemGiB != 22 || p.vcpus() != 12 || cpuList(p.CPUs) != "4-15" || cpuList(p.Host) != "0-3" || p.GiBPages {
		t.Fatalf("plan = %+v, vcpus %d", p, p.vcpus())
	}
	p.GiBPages = true // mode install --pages 1g
	want := "systemd.unit=macoine.target hugepagesz=1G hugepages=22 " +
		"isolcpus=domain,managed_irq,4-15 nohz_full=4-15 rcu_nocbs=4-15 irqaffinity=0-3 " +
		"systemd.mask=timers.target systemd.mask=anacron.service"
	if got := p.kernelArgs(); !strings.HasPrefix(got, want) || !strings.Contains(got, " systemd.mask=systemd-oomd.service ") {
		t.Fatalf("kernelArgs = %q", got)
	}
	// The pinned CPUs 4-15 are six cores of two threads: the guest sees as much.
	if got := p.smp(); got != "-smp cores=6,threads=2" {
		t.Fatalf("smp = %q", got)
	}
	// Under four cores nothing is isolated: Linux keeps sharing them.
	if small := makePlan(8, cs[:2], 4); len(small.CPUs) != 0 || small.MemGiB != 4 ||
		strings.Contains(small.kernelArgs(), "isolcpus") || small.smp() != "" {
		t.Fatalf("small plan = %+v", small)
	}
}

// The 16 GB desktop: 15723328 kB (14.99 GiB), a 512 MiB carve-out, 6 cores
// whose threads are k and k+6.
func TestPlanOfASixCoreDesktop(t *testing.T) {
	var cs [][]int
	for k := range 6 {
		cs = append(cs, []int{k, k + 6})
	}
	p := makePlan(15723328.0/(1<<20), cs, hostKeepGiB(512<<20))
	if p.MemGiB != 9 || p.vcpus() != 8 || cpuList(p.CPUs) != "2-5,8-11" || cpuList(p.Host) != "0-1,6-7" {
		t.Fatalf("plan = %+v, vcpus %d", p, p.vcpus())
	}
	// vCPU i is pinned to CPUs[i]: siblings stay adjacent, as -smp threads=2 has them.
	if want := []int{2, 8, 3, 9, 4, 10, 5, 11}; !slices.Equal(p.CPUs, want) {
		t.Fatalf("CPUs = %v, want %v", p.CPUs, want)
	}
	if got := p.smp(); got != "-smp cores=4,threads=2" {
		t.Fatalf("smp = %q", got)
	}
	// On transparent huge pages, the default, nothing is set aside at boot.
	if got := p.kernelArgs(); strings.Contains(got, "hugepage") || !strings.HasPrefix(got, "systemd.unit=macoine.target isolcpus=") {
		t.Fatalf("kernelArgs = %q", got)
	}
}

// The serial logs of the hang (the firmware's console codes alone) and of a boot.
func TestBeforeOpenCore(t *testing.T) {
	hung := "\x1b[2J\x1b[001;001H\x1b[=3h\x1b[2J\x1b[001;001H\x1b[8;056;240t\x1b[2J\x1b[001;001H"
	booted := hung + "#[EB|LOG:EXITBS:START] _\n#[EB|LOG:EXITBS:END] _\n#[EB|B:BOOT]\n"
	for log, want := range map[string]bool{hung: true, booted: false, "": false} {
		if got := beforeOpenCore([]byte(log)); got != want {
			t.Errorf("beforeOpenCore(%q) = %v", log, got)
		}
	}
}

func TestHostKeepFollowsTheGPUsOwnMemory(t *testing.T) {
	for _, c := range []struct {
		own  uint64
		keep int
	}{{0, 5}, {512 << 20, 5}, {2 << 30, 4}, {4 << 30, 4}, {16 << 30, 4}} {
		if got := hostKeepGiB(c.own); got != c.keep {
			t.Errorf("hostKeepGiB(%d MiB) = %d, want %d", c.own>>20, got, c.keep)
		}
	}
}

func TestDesktopSDLDriver(t *testing.T) {
	for _, c := range []struct{ session, desktop, want string }{
		{"wayland", "GNOME", "x11"},
		{"wayland", "ubuntu:GNOME", "x11"},
		{"x11", "GNOME", ""},
		{"wayland", "sway", ""},
		{"wayland", "KDE", ""},
	} {
		t.Setenv("XDG_SESSION_TYPE", c.session)
		t.Setenv("XDG_CURRENT_DESKTOP", c.desktop)
		if got := desktopSDLDriver(); got != c.want {
			t.Errorf("%s on %s: %q, want %q", c.desktop, c.session, got, c.want)
		}
	}
}

// The GRUB script, run as update-grub would, writes an entry GRUB parses, on a
// /boot kernel at 7.2 or later. Needs GRUB's tools and such a kernel.
func TestGrubScriptMakesAValidEntry(t *testing.T) {
	if _, err := exec.LookPath("grub-script-check"); err != nil || newestKernel(7, 2) == "" {
		t.Skip("needs grub-script-check and a Linux 7.2+ kernel in /boot")
	}
	script := filepath.Join(t.TempDir(), "42_macoine")
	if err := os.WriteFile(script, []byte(grubScript("systemd.unit=macoine.target hugepages=20")), 0o755); err != nil {
		t.Fatal(err)
	}
	c := exec.Command("sh", script)
	// Ubuntu's kdump-tools adds crashkernel=, which the entry leaves out; a
	// glob character stays as it is, beside a file it would match.
	c.Dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(c.Dir, "acpi_osi=x"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	c.Env = append(os.Environ(), "GRUB_DEVICE_UUID=1111", "GRUB_DEVICE_BOOT_UUID=1111",
		"GRUB_CMDLINE_LINUX=acpi_osi=* ", "GRUB_CMDLINE_LINUX_DEFAULT=quiet splash crashkernel=2G-4G:320M,4G-32G:512M tsc=nowatchdog")
	out, err := c.Output()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	entry := string(out)
	for _, s := range []string{"--id macoine-macos",
		"root=UUID=1111 ro acpi_osi=* quiet splash tsc=nowatchdog systemd.unit=macoine.target hugepages=20\n",
		"vmlinuz-", "initrd ", "set timeout_style=menu", "${timeout}"} {
		if !strings.Contains(entry, s) {
			t.Errorf("entry lacks %q:\n%s", s, entry)
		}
	}
	if strings.Contains(entry, "crashkernel") {
		t.Errorf("entry keeps crashkernel=:\n%s", entry)
	}
	check := exec.Command("grub-script-check")
	check.Stdin = strings.NewReader(entry)
	if out, err := check.CombinedOutput(); err != nil {
		t.Fatalf("grub-script-check: %v: %s\n%s", err, out, entry)
	}
}

func TestSessionAndSway(t *testing.T) {
	u := sessionUnit("luan", "/home/luan/.config/macoine/sway.conf")
	for _, s := range []string{"User=luan\n", "PAMName=login\n", "TTYPath=/dev/tty1\n", "OOMScoreAdjust=-500\n",
		"Restart=on-failure\n", "RestartMode=direct\n", "OnFailure=macoine-linux.service\n", "plymouth deactivate",
		`echo performance > "$$p/scaling_governor"`, `echo 1 > "$$d/pp_power_profile_mode"`,
		"echo advise > /sys/kernel/mm/transparent_hugepage/shmem_enabled; echo 1 > /proc/sys/vm/compact_memory",
		"ExecStart=/usr/bin/sway -c /home/luan/.config/macoine/sway.conf\n"} {
		if !strings.Contains(u, s) {
			t.Errorf("session unit lacks %q", s)
		}
	}
	if r := polkitRule("luan"); !strings.Contains(r, `subject.user == "luan"`) || !strings.Contains(r, `"macoine-linux.service"`) {
		t.Errorf("polkit rule:\n%s", r)
	}
	_, noSway := exec.LookPath("sway")
	if _, err := exec.LookPath("systemd-analyze"); err == nil && noSway == nil {
		dir := t.TempDir()
		for name, text := range map[string]string{"macoine.target": targetUnit, "macoine-session.service": u, "macoine-linux.service": linuxUnit} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		out, _ := exec.Command("systemd-analyze", "verify", "--man=no", filepath.Join(dir, "macoine.target"),
			filepath.Join(dir, "macoine-session.service"), filepath.Join(dir, "macoine-linux.service")).CombinedOutput()
		for _, l := range strings.Split(string(out), "\n") { // the host's other units may warn too
			if strings.Contains(l, "macoine") {
				t.Errorf("systemd-analyze verify: %s", l)
			}
		}
	}
	c := swayConf("/home/luan/.local/bin/macoine", "tahoe")
	for _, s := range []string{
		"exec /home/luan/.local/bin/macoine mode run tahoe\n",
		"bindsym --locked XF86MonBrightnessUp exec brightnessctl set 5%+\n",
		"bindsym --locked Ctrl+Alt+Shift+BackSpace exec systemctl start --no-block macoine-linux.service || systemctl reboot\n",
		"bindsym --locked XF86AudioRaiseVolume exec wpctl set-volume -l 1.0 @DEFAULT_AUDIO_SINK@ 5%+\n",
		"bindsym Ctrl+Alt+Shift+w exec /home/luan/.local/bin/macoine mode tool wifi\n",
		"bindsym Ctrl+Alt+Shift+b exec /home/luan/.local/bin/macoine mode tool bluetooth\n",
		`for_window [app_id="^(macoine-tool|blueman-manager)$"] floating enable`,
	} {
		if !strings.Contains(c, s) {
			t.Errorf("sway config lacks %q:\n%s", s, c)
		}
	}
	if strings.Contains(c, "for_window [title") {
		t.Errorf("sway config places windows itself:\n%s", c)
	}
}

// The screens the entry waits for are every one it has seen, so a screen
// plugged in once is waited for at the boots after.
func TestRememberScreens(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".config", "macoine"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := rememberScreens(); len(got) != 0 {
		t.Fatalf("nothing seen yet, got %v", got)
	}
	rememberScreens("eDP-1")
	rememberScreens("eDP-1", "HDMI-A-1")
	if got := rememberScreens(); !slices.Equal(got, []string{"eDP-1", "HDMI-A-1"}) {
		t.Fatalf("seen = %v", got)
	}
}

// The entry's boot, in a headless sway: the second screen comes up a second
// after the entry starts waiting, and each display's window, an X11 one titled
// as reims-vgpu's SDL3 windows are, opens full screen on its own screen. Needs
// sway, swaymsg, Xwayland and zenity.
func TestWindowsGoFullScreenOnTheirScreens(t *testing.T) {
	for _, tool := range []string{"sway", "swaymsg", "Xwayland", "zenity"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("needs " + tool)
		}
	}
	dir := t.TempDir()
	conf := filepath.Join(dir, "sway.conf")
	if err := os.WriteFile(conf, []byte("xwayland enable\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "sway.sock")
	t.Setenv("SWAYSOCK", sock)
	sway := exec.Command("sway", "-c", conf)
	sway.Env = append(os.Environ(), "XDG_RUNTIME_DIR="+dir, "WLR_BACKENDS=headless",
		"WLR_HEADLESS_OUTPUTS=1", "WLR_LIBINPUT_NO_DEVICES=1", "WLR_RENDERER=pixman")
	if err := sway.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sway.Process.Kill(); _ = sway.Wait() }()
	for i := 0; exec.Command("swaymsg", "-t", "get_version").Run() != nil; i++ {
		if i == 40 {
			t.Fatal("sway never answered")
		}
		time.Sleep(250 * time.Millisecond)
	}
	if outs := settleScreens([]string{"HEADLESS-1"}, 10*time.Second); !slices.Equal(outs, []string{"HEADLESS-1"}) {
		t.Fatalf("sway's screens = %v", outs)
	}

	go func() {
		time.Sleep(time.Second)
		_ = exec.Command("swaymsg", "create_output").Run()
	}()
	start := time.Now()
	outs := settleScreens([]string{"HEADLESS-1", "HEADLESS-2"}, 8*time.Second)
	if !slices.Equal(outs, []string{"HEADLESS-1", "HEADLESS-2"}) || time.Since(start) > 4*time.Second {
		t.Fatalf("settled on %v after %v", outs, time.Since(start))
	}
	if err := placeWindows(outs); err != nil {
		t.Fatal(err)
	}
	// Both open on the screen in focus, the second here: one of them must move.
	if err := exec.Command("swaymsg", "focus output HEADLESS-2").Run(); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"Reims vGPU (port 1) — input capture off", "Reims vGPU — input capture off"} {
		if err := exec.Command("swaymsg", fmt.Sprintf("exec env GDK_BACKEND=x11 zenity --info --title '%s' --text x", title)).Run(); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]string{"Reims vGPU — input capture off": "HEADLESS-1", "Reims vGPU (port 1) — input capture off": "HEADLESS-2"}
	var got map[string]string
	for range 40 {
		if got = fullScreenWindows(t); maps.Equal(got, want) {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if !maps.Equal(got, want) {
		t.Fatalf("full-screen windows by screen = %v, want %v", got, want)
	}

	// mode tool: the display in focus leaves full screen while the tool runs,
	// the other stays, and both are full screen after.
	if err := exec.Command("swaymsg", `[title="^Reims vGPU — "] focus`).Run(); err != nil {
		t.Fatal(err)
	}
	var during map[string]string
	_ = overMacOS(func() error { during = fullScreenWindows(t); return nil })
	if w := map[string]string{"Reims vGPU (port 1) — input capture off": "HEADLESS-2"}; !maps.Equal(during, w) {
		t.Errorf("full screen while a tool runs = %v, want %v", during, w)
	}
	if got := fullScreenWindows(t); !maps.Equal(got, want) {
		t.Errorf("full screen after the tool = %v, want %v", got, want)
	}
}

// fullScreenWindows is each full-screen window's title and its screen.
func fullScreenWindows(t *testing.T) map[string]string {
	b, err := exec.Command("swaymsg", "-r", "-t", "get_tree").Output()
	if err != nil {
		t.Fatal(err)
	}
	type node struct {
		Type           string `json:"type"`
		Name           string `json:"name"`
		FullscreenMode int    `json:"fullscreen_mode"`
		Nodes          []node `json:"nodes"`
		FloatingNodes  []node `json:"floating_nodes"`
	}
	var root node
	if err := json.Unmarshal(b, &root); err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	var walk func(n node, output string)
	walk = func(n node, output string) {
		if n.Type == "output" {
			output = n.Name
		}
		if strings.HasSuffix(n.Type, "con") && n.FullscreenMode == 1 { // a workspace says 1 too
			found[n.Name] = output
		}
		for _, c := range slices.Concat(n.Nodes, n.FloatingNodes) {
			walk(c, output)
		}
	}
	walk(root, "")
	return found
}

func TestSavedDefault(t *testing.T) {
	for _, c := range []struct {
		in, out string
		changed bool
	}{
		{"GRUB_DEFAULT=0\nGRUB_TIMEOUT=5\n", "GRUB_DEFAULT=saved\nGRUB_TIMEOUT=5\n", true},
		{"# c\n  GRUB_DEFAULT=\"Debian\"\n", "# c\nGRUB_DEFAULT=saved\n", true},
		{"GRUB_DEFAULT=saved\n", "GRUB_DEFAULT=saved\n", false},
		{"GRUB_TIMEOUT=5\n", "GRUB_DEFAULT=saved\nGRUB_TIMEOUT=5\n", true},
	} {
		if out, changed := savedDefault(c.in); out != c.out || changed != c.changed {
			t.Errorf("savedDefault(%q) = %q, %v", c.in, out, changed)
		}
	}
}
