//go:build linux

package host

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// Inspect returns the Linux host's facts. The hypervisor is KVM; Report.WHPX
// carries its state so the shared start checks and UI keep one field:
// ready = /dev/kvm opens read-write, no_hypervisor = no /dev/kvm (virtualization
// off in firmware or kvm module not loaded), missing = /dev/kvm exists but this
// user may not open it.
func Inspect(dataRoot string) Report {
	n := runtime.NumCPU()
	displays := probeDisplays()
	primary := PrimaryDisplayOf(displays)
	presets, rec := RecommendDisplayPresets(primary)
	rep := Report{
		OS:                    runtime.GOOS,
		Arch:                  runtime.GOARCH,
		LogicalCPUs:           n,
		PhysicalCores:         physicalCores(),
		CPUTopology:           DefaultCPUTopology(n),
		DataRoot:              dataRoot,
		DeepBackingChains:     InspectVMDiskChains(dataRoot),
		WHPX:                  kvmState(),
		Displays:              displays,
		PrimaryDisplay:        primary,
		RecommendedResolution: rec,
		DisplayPresets:        presets,
		ProcessorScheduling:   probeProcessorScheduling(),
		Audio:                 ProbeAudio(),
	}
	if total, avail, ok := meminfoGB(); ok {
		rep.TotalRAMGB, rep.AvailRAMGB = total, avail
		// QEMU preallocates all guest RAM at start (prealloc=on), so what a VM
		// needs free is MemAvailable, Linux's counterpart of Windows' commit.
		rep.CommitLimitGB, rep.CommitAvailGB = total, avail
		if total > 0 {
			rep.MemoryLoadPct = int((total - avail) / total * 100)
		}
	}
	if free, ok := freeDiskGB(dataRoot); ok {
		rep.FreeDiskGB = free
	}
	rep.GPUs = ProbeVulkanGPUs()
	rep.RecommendedGPU = PickRecommendedGPU(rep.GPUs)
	if b, err := os.ReadFile("/sys/devices/system/clocksource/clocksource0/available_clocksource"); err == nil {
		rep.TSCUnstable = !slices.Contains(strings.Fields(string(b)), "tsc")
	}
	return rep
}

func kvmState() WHPXState {
	f, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0)
	switch {
	case err == nil:
		_ = f.Close()
		return WHPXReady
	case errors.Is(err, os.ErrNotExist):
		return WHPXNoHypervisor
	default:
		return WHPXMissing
	}
}

// CommitAvailGB is MemAvailable on Linux (see Inspect).
func CommitAvailGB() (float64, bool) {
	_, avail, ok := meminfoGB()
	return avail, ok
}

func meminfoGB() (total, avail float64, ok bool) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	var gotTotal, gotAvail bool
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		kb, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			total, gotTotal = kb/(1024*1024), true
		case "MemAvailable:":
			avail, gotAvail = kb/(1024*1024), true
		}
	}
	return total, avail, gotTotal && gotAvail
}

// freeDiskGB reports free space on the file system holding dir, or on its
// nearest existing parent when dir does not exist yet (first-run data root).
func freeDiskGB(dir string) (float64, bool) {
	if dir == "" {
		return 0, false
	}
	for p := filepath.Clean(dir); ; p = filepath.Dir(p) {
		var st unix.Statfs_t
		if err := unix.Statfs(p, &st); err == nil {
			return float64(st.Bavail) * float64(st.Bsize) / (1 << 30), true
		}
		if p == filepath.Dir(p) {
			return 0, false
		}
	}
}

// physicalCores counts distinct (package, core) pairs in sysfs.
func physicalCores() int {
	paths, _ := filepath.Glob("/sys/devices/system/cpu/cpu[0-9]*/topology/core_id")
	seen := map[string]bool{}
	for _, p := range paths {
		core, err1 := os.ReadFile(p)
		pkg, err2 := os.ReadFile(filepath.Join(filepath.Dir(p), "physical_package_id"))
		if err1 != nil || err2 != nil {
			continue
		}
		seen[strings.TrimSpace(string(pkg))+"/"+strings.TrimSpace(string(core))] = true
	}
	return len(seen)
}

// ProbeVulkanGPUs lists the host's Vulkan devices from `vulkaninfo --summary`
// (vulkan-tools); none when it is not installed. reims-ctl picks the VM's GPU
// itself, so this only feeds doctor and the UI.
func ProbeVulkanGPUs() []GPUInfo {
	out, err := exec.Command("vulkaninfo", "--summary").Output()
	if err != nil {
		return nil
	}
	var gpus []GPUInfo
	for _, p := range parseVulkanSummary(string(out)) {
		g := GPUInfo{Name: p.probe.Name, DriverVersion: p.driver, Kind: ClassifyGPU(p.probe.Name)}
		gpus = append(gpus, EvaluateGPUCompat(g, &p.probe))
	}
	return gpus
}

type vulkanSummaryDevice struct {
	driver string
	probe  VulkanDeviceProbe
}

// parseVulkanSummary reads the "Devices:" section of `vulkaninfo --summary`:
// one "GPUn:" block per device with "key = value" lines.
func parseVulkanSummary(text string) []vulkanSummaryDevice {
	var out []vulkanSummaryDevice
	var cur *vulkanSummaryDevice
	inDevices := false
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case line == "Devices:":
			inDevices = true
			continue
		case !inDevices:
			continue
		case strings.HasPrefix(line, "GPU") && strings.HasSuffix(line, ":"):
			out = append(out, vulkanSummaryDevice{})
			cur = &out[len(out)-1]
			continue
		}
		if cur == nil {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch k {
		case "deviceName":
			cur.probe.Name = v
		case "driverInfo":
			cur.driver = v
		case "vendorID":
			cur.probe.VendorID = parseHex32(v)
		case "deviceID":
			cur.probe.DeviceID = parseHex32(v)
		case "apiVersion":
			cur.probe.APIVersion = parseVulkanVersion(v)
		case "deviceType":
			switch strings.TrimPrefix(v, "PHYSICAL_DEVICE_TYPE_") {
			case "INTEGRATED_GPU":
				cur.probe.DeviceType = 1
			case "DISCRETE_GPU":
				cur.probe.DeviceType = 2
			case "VIRTUAL_GPU":
				cur.probe.DeviceType = 3
			case "CPU":
				cur.probe.DeviceType = 4
			}
		}
	}
	return out
}

func parseHex32(s string) uint32 {
	v, _ := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(s), "0x"), 16, 32)
	return uint32(v)
}

// parseVulkanVersion turns "1.4.335" into VK_MAKE_API_VERSION(0, 1, 4, 335).
func parseVulkanVersion(s string) uint32 {
	parts := strings.SplitN(s, ".", 3)
	if len(parts) < 2 {
		return 0
	}
	major, _ := strconv.ParseUint(parts[0], 10, 32)
	minor, _ := strconv.ParseUint(parts[1], 10, 32)
	var patch uint64
	if len(parts) == 3 {
		patch, _ = strconv.ParseUint(parts[2], 10, 32)
	}
	return uint32(major<<22 | minor<<12 | patch)
}

func PinProcessToPCores(pid uint32, mask uint64) error {
	return SetProcessAffinityMask(pid, mask)
}

// SetProcessAffinityMask pins every thread of pid (QEMU's vCPU threads among
// them) to the CPUs in mask.
func SetProcessAffinityMask(pid uint32, mask uint64) error {
	var set unix.CPUSet
	for i := 0; i < 64; i++ {
		if mask&(1<<uint(i)) != 0 {
			set.Set(i)
		}
	}
	if set.Count() == 0 {
		return fmt.Errorf("empty CPU mask")
	}
	tids, err := os.ReadDir(fmt.Sprintf("/proc/%d/task", pid))
	if err != nil {
		return err
	}
	var firstErr error
	for _, t := range tids {
		tid, err := strconv.Atoi(t.Name())
		if err != nil {
			continue
		}
		if err := unix.SchedSetaffinity(tid, &set); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// GetProcessAffinityMask returns pid's affinity and the system's (all online
// CPUs, as far as a 64-bit mask holds them).
func GetProcessAffinityMask(pid uint32) (uint64, uint64, error) {
	var set unix.CPUSet
	if err := unix.SchedGetaffinity(int(pid), &set); err != nil {
		return 0, 0, err
	}
	var mask uint64
	for i := 0; i < 64; i++ {
		if set.IsSet(i) {
			mask |= 1 << uint(i)
		}
	}
	return mask, AllCPUsMask(runtime.NumCPU()), nil
}

// ProtectVM keeps a running VM's RAM out of swap (zram too) and gives its CPU
// time priority over the host's other apps, through the systemd user scope
// QEMU runs in (reims-ctl starts it in one). No root: the user manager
// delegates the cpu and memory controllers. Lasts until the VM stops.
func ProtectVM(pid int) error {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return err
	}
	unit := filepath.Base(strings.TrimSpace(string(b))) // 0::/user.slice/.../reims-ctl-tahoe.scope
	if !strings.HasSuffix(unit, ".scope") {
		return fmt.Errorf("QEMU (pid %d) runs in no systemd scope (%s)", pid, unit)
	}
	return exec.Command("systemctl", "--user", "set-property", "--runtime", unit,
		"MemorySwapMax=0", "CPUWeight=1000").Run()
}

// DisableProcessPowerThrottling has no Linux counterpart (EcoQoS is Windows').
func DisableProcessPowerThrottling(pid uint32) error { return errors.ErrUnsupported }

func EnableWHPXElevated() error {
	return fmt.Errorf("WHPX is Windows'; on Linux enable virtualization (VT-x/AMD-V) in the firmware and load kvm")
}
