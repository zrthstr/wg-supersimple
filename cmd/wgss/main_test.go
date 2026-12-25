package main

import "testing"

func TestRegionStateRoundTrip(t *testing.T) {
	stateDir = t.TempDir()
	if got := readRegion("wg0"); got != "" {
		t.Errorf("expected empty before write, got %q", got)
	}
	recordRegion("wg0", "swiss")
	if got := readRegion("wg0"); got != "swiss" {
		t.Errorf("readRegion = %q, want swiss", got)
	}
	// different interface is independent
	if got := readRegion("wg1"); got != "" {
		t.Errorf("wg1 should be empty, got %q", got)
	}
}

func TestChooseNextOrder(t *testing.T) {
	src := []string{"a", "b", "c"}
	cases := []struct {
		current, want string
	}{
		{"a", "b"},
		{"b", "c"},
		{"c", "a"},  // wraps
		{"", "a"},   // unknown current -> first
		{"zz", "a"}, // absent current -> first
	}
	for _, tc := range cases {
		if got := chooseNext(src, tc.current, false); got != tc.want {
			t.Errorf("chooseNext(%q) = %q, want %q", tc.current, got, tc.want)
		}
	}
}

func TestChooseNextRandomAvoidsCurrent(t *testing.T) {
	src := []string{"a", "b"}
	for i := 0; i < 50; i++ {
		if got := chooseNext(src, "a", true); got == "a" {
			t.Fatalf("random next returned current %q", got)
		}
	}
	// single-element source must return that element even in random mode
	if got := chooseNext([]string{"only"}, "only", true); got != "only" {
		t.Errorf("single-element random = %q", got)
	}
}
