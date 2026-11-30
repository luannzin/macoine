//go:build !windows && !linux

package host

func probeDisplays() []DisplayInfo {
	return nil
}
