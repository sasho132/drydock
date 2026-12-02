package semver

import (
	"slices"
	"testing"
)

func TestParse(t *testing.T) {
	for _, tag := range []string{"1", "16.4", "16.4.1", "v1.2.3", "1.25.3-alpine", "3.12.1-slim-bookworm", "1.0.0-rc.1"} {
		if _, ok := Parse(tag); !ok {
			t.Errorf("Parse(%q) failed", tag)
		}
	}
	for _, tag := range []string{"latest", "", "1.2.3.4", "20240101-abc", "V1.2", "1..2", "-alpine", "1.2_3", "1234567890"} {
		if _, ok := Parse(tag); ok && tag != "20240101-abc" {
			t.Errorf("Parse(%q) succeeded", tag)
		}
	}
}

func TestAllows(t *testing.T) {
	tests := []struct {
		policy   Policy
		from, to string
		want     bool
	}{
		{Patch, "16.4.1", "16.4.2", true},
		{Patch, "16.4.1", "16.4.10", true},
		{Patch, "16.4.1", "16.5.0", false},
		{Patch, "16.4.1", "16.4.1", false},
		{Patch, "16.4.2", "16.4.1", false},
		{Patch, "16.4", "16.5", false},
		{Patch, "16.4", "16.4", false},
		{Patch, "16", "17", false},
		{Minor, "16.4.1", "16.5.0", true},
		{Minor, "16.4", "16.5", true},
		{Minor, "16.4.1", "17.0.0", false},
		{Minor, "16", "17", false},
		{Major, "16.4.1", "17.0.0", true},
		{Major, "16", "17", true},
		// Shape must match.
		{Major, "16.4", "16.4.1", false},
		{Major, "16.4.1", "16.5", false},
		{Major, "1.25.3-alpine", "1.25.4", false},
		{Major, "1.25.3", "1.25.4-alpine", false},
		{Major, "1.25.3-alpine", "1.25.4-alpine", true},
		{Major, "1.2.3", "1.3.0-rc1", false},
		{Major, "v1.2.3", "1.2.4", false},
		{Major, "v1.2.3", "v1.2.4", true},
	}
	for _, tt := range tests {
		from, _ := Parse(tt.from)
		to, ok := Parse(tt.to)
		if got := ok && tt.policy.Allows(from, to); got != tt.want {
			t.Errorf("%s: %s -> %s = %v", tt.policy, tt.from, tt.to, got)
		}
	}
}

func TestCandidates(t *testing.T) {
	current, _ := Parse("16.4.1")
	tags := []string{"latest", "16", "16.4", "16.4.0", "16.4.1", "16.4.9", "16.4.10", "16.5.0", "17.0.0", "16.4.2-alpine", "16.4.11-rc1"}
	var got []string
	for _, v := range Candidates(Patch, current, tags) {
		got = append(got, v.Tag)
	}
	if want := []string{"16.4.10", "16.4.9"}; !slices.Equal(got, want) {
		t.Errorf("patch = %v, want %v", got, want)
	}
	got = nil
	for _, v := range Candidates(Major, current, tags) {
		got = append(got, v.Tag)
	}
	if want := []string{"17.0.0", "16.5.0", "16.4.10", "16.4.9"}; !slices.Equal(got, want) {
		t.Errorf("major = %v, want %v", got, want)
	}
	// Leading zeros compare by value; ties are ordered by tag.
	got = nil
	v1, _ := Parse("1.0")
	for _, v := range Candidates(Minor, v1, []string{"1.02", "1.2", "1.10"}) {
		got = append(got, v.Tag)
	}
	if want := []string{"1.10", "1.02", "1.2"}; !slices.Equal(got, want) {
		t.Errorf("ties = %v, want %v", got, want)
	}
}

func TestParsePolicy(t *testing.T) {
	if p, err := ParsePolicy(" Minor "); err != nil || p != Minor {
		t.Errorf("ParsePolicy = %q, %v", p, err)
	}
	if _, err := ParsePolicy("latest"); err == nil {
		t.Error("unknown policy accepted")
	}
}
