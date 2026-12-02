package version

import (
	"runtime/debug"
	"testing"
)

func TestFromBuildInfo(t *testing.T) {
	vcs := []debug.BuildSetting{
		{Key: "vcs.revision", Value: "5f3db344fe81d7e476370917da964f0b8ad74d22"},
		{Key: "vcs.time", Value: "2026-12-02T03:47:24Z"},
	}
	tests := []struct {
		name                string
		main                string
		settings            []debug.BuildSetting
		in                  [3]string
		version, commit, at string
	}{
		{"go install of a tag", "v0.4.0", nil, [3]string{"dev", unset, unset}, "v0.4.0", unset, unset},
		{"build in a checkout", "v0.4.1-0.20261202034724-5f3db344fe81+dirty", vcs, [3]string{"dev", unset, unset},
			"v0.4.1-0.20261202034724-5f3db344fe81+dirty", "5f3db34", "2026-12-02T03:47:24Z"},
		{"no version control", "(devel)", nil, [3]string{"dev", unset, unset}, "dev", unset, unset},
		{"stamped by make", "v0.4.0", vcs, [3]string{"v0.4.0-3-gabc", "abc1234", "2026-12-01T00:00:00Z"},
			"v0.4.0-3-gabc", "abc1234", "2026-12-01T00:00:00Z"},
		{"partly stamped", "v0.4.0", vcs, [3]string{"v1.0.0", unset, ""}, "v1.0.0", "5f3db34", "2026-12-02T03:47:24Z"},
	}
	for _, tt := range tests {
		info := &debug.BuildInfo{Main: debug.Module{Version: tt.main}, Settings: tt.settings}
		v, c, d := fromBuildInfo(info, tt.in[0], tt.in[1], tt.in[2])
		if v != tt.version || c != tt.commit || d != tt.at {
			t.Errorf("%s: got %q %q %q, want %q %q %q", tt.name, v, c, d, tt.version, tt.commit, tt.at)
		}
	}
}
