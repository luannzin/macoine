//go:build linux

package host

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func probeDisplays() []DisplayInfo { return drmDisplays("/sys/class/drm") }

// drmDisplays lists the connected outputs under a DRM sysfs root: each one's
// preferred mode (the first line of modes) and, from its EDID's width in cm,
// GNOME's default scale (200% from 192 dpi with 1200 lines or more). The
// built-in panel is primary where there is one, else the first output.
// ponytail: a scale or primary screen set in the desktop's settings is not
// seen; read Mutter's DisplayConfig over D-Bus if the presets come out wrong.
func drmDisplays(root string) []DisplayInfo {
	paths, _ := filepath.Glob(filepath.Join(root, "card*-*", "status"))
	var out []DisplayInfo
	for _, status := range paths {
		dir := filepath.Dir(status)
		if s, _ := os.ReadFile(status); strings.TrimSpace(string(s)) != "connected" {
			continue
		}
		modes, _ := os.ReadFile(filepath.Join(dir, "modes"))
		first, _, _ := strings.Cut(string(modes), "\n")
		var w, h int
		if _, err := fmt.Sscanf(first, "%dx%d", &w, &h); err != nil {
			continue
		}
		_, name, _ := strings.Cut(filepath.Base(dir), "-") // card1-eDP-1 -> eDP-1
		d := DisplayInfo{Name: name, Width: w, Height: h, ScalePct: 100}
		if edid, _ := os.ReadFile(filepath.Join(dir, "edid")); len(edid) > 22 && edid[21] > 0 {
			if dpi := float64(w) / (float64(edid[21]) / 2.54); dpi >= 192 && h >= 1200 {
				d.ScalePct = 200
			}
		}
		out = append(out, d)
	}
	primary := 0
	for i, d := range out {
		if strings.HasPrefix(d.Name, "eDP") || strings.HasPrefix(d.Name, "LVDS") || strings.HasPrefix(d.Name, "DSI") {
			primary = i
			break
		}
	}
	if len(out) > 0 {
		out[primary].Primary = true
	}
	return out
}
