//go:build linux

package host

import (
	"os"
	"path/filepath"
	"testing"
)

// A HiDPI laptop panel (2880x1800 on 30 cm: 244 dpi) and a 1080p monitor
// (53 cm) are listed with GNOME's default scales, the panel primary; a
// disconnected output is not.
func TestDRMDisplays(t *testing.T) {
	root := t.TempDir()
	out := func(name, status, modes string, cm byte) {
		dir := filepath.Join(root, name)
		edid := make([]byte, 128)
		edid[21] = cm
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for f, b := range map[string][]byte{"status": []byte(status + "\n"), "modes": []byte(modes), "edid": edid} {
			if err := os.WriteFile(filepath.Join(dir, f), b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	out("card1-HDMI-A-1", "connected", "1920x1080\n1280x720\n", 53)
	out("card1-eDP-1", "connected", "2880x1800\n", 30)
	out("card1-DP-1", "disconnected", "", 0)
	got := drmDisplays(root)
	if len(got) != 2 {
		t.Fatalf("got %+v, want 2 displays", got)
	}
	byName := map[string]DisplayInfo{got[0].Name: got[0], got[1].Name: got[1]}
	if p := byName["eDP-1"]; p.Width != 2880 || p.Height != 1800 || p.ScalePct != 200 || !p.Primary {
		t.Fatalf("eDP-1 = %+v", p)
	}
	if m := byName["HDMI-A-1"]; m.Width != 1920 || m.ScalePct != 100 || m.Primary {
		t.Fatalf("HDMI-A-1 = %+v", m)
	}
}

// `vulkaninfo --summary` of an Ubuntu 26.04 host with a Ryzen 7 5700U (RADV
// RENOIR) and llvmpipe: the GPU is integrated and supported, llvmpipe is a CPU
// device and unsupported.
func TestParseVulkanSummary(t *testing.T) {
	text := `==========
VULKANINFO
==========

Devices:
========
GPU0:
	apiVersion         = 1.4.335
	driverVersion      = 26.0.8
	vendorID           = 0x1002
	deviceID           = 0x164c
	deviceType         = PHYSICAL_DEVICE_TYPE_INTEGRATED_GPU
	deviceName         = AMD Radeon Graphics (RADV RENOIR)
	driverInfo         = Mesa 26.0.8-1ubuntu0.3
GPU1:
	apiVersion         = 1.4.335
	vendorID           = 0x10005
	deviceID           = 0x0000
	deviceType         = PHYSICAL_DEVICE_TYPE_CPU
	deviceName         = llvmpipe (LLVM 21.1.8, 256 bits)
`
	devs := parseVulkanSummary(text)
	if len(devs) != 2 {
		t.Fatalf("got %d devices, want 2", len(devs))
	}
	d := devs[0]
	if d.probe.Name != "AMD Radeon Graphics (RADV RENOIR)" || d.probe.VendorID != 0x1002 || d.probe.DeviceID != 0x164c ||
		d.probe.DeviceType != 1 || d.driver != "Mesa 26.0.8-1ubuntu0.3" {
		t.Fatalf("GPU0 = %+v", d)
	}
	if got := FormatVulkanVersion(d.probe.APIVersion); got != "1.4.335" {
		t.Fatalf("apiVersion = %q", got)
	}
	g := EvaluateGPUCompat(GPUInfo{Name: d.probe.Name, Kind: ClassifyGPU(d.probe.Name)}, &d.probe)
	if g.Kind != GPUIntegrated || g.Compat != GPUCompatSupported {
		t.Fatalf("RADV GPU = %+v", g)
	}
	cpu := EvaluateGPUCompat(GPUInfo{Name: devs[1].probe.Name, Kind: ClassifyGPU(devs[1].probe.Name)}, &devs[1].probe)
	if cpu.Compat != GPUCompatUnsupported {
		t.Fatalf("llvmpipe = %+v", cpu)
	}
}
