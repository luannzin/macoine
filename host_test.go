package main

import (
	"slices"
	"testing"
)

func TestCPUListRoundTrip(t *testing.T) {
	for _, c := range []struct {
		list string
		cpus []int
	}{
		{"0-1", []int{0, 1}},
		{"0,8", []int{0, 8}},
		{"4-15", []int{4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}},
		{"2-3,6-7,9", []int{2, 3, 6, 7, 9}},
	} {
		if got := parseCPUList(c.list); !slices.Equal(got, c.cpus) {
			t.Errorf("parseCPUList(%q) = %v", c.list, got)
		}
		if got := cpuList(c.cpus); got != c.list {
			t.Errorf("cpuList(%v) = %q, want %q", c.cpus, got, c.list)
		}
	}
}
