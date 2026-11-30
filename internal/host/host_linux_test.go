//go:build linux

package host

import "testing"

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
