package memlimit

import (
	"io/fs"
	"testing"
)

func files(m map[string]string) func(string) ([]byte, error) {
	return func(name string) ([]byte, error) {
		if v, ok := m[name]; ok {
			return []byte(v), nil
		}
		return nil, fs.ErrNotExist
	}
}

func TestFromCgroup(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  int64
	}{
		{"cgroup v2 limit", map[string]string{cgroupV2: "1073741824\n"}, 1073741824 / 10 * 9},
		{"cgroup v2 without a limit", map[string]string{cgroupV2: "max\n"}, 0},
		{"cgroup v1 limit", map[string]string{cgroupV1: "536870912\n"}, 536870912 / 10 * 9},
		{"cgroup v1 without a limit", map[string]string{cgroupV1: "9223372036854771712\n"}, 0},
		{"no cgroup", nil, 0},
		{"garbage", map[string]string{cgroupV2: "lots"}, 0},
		{"zero", map[string]string{cgroupV2: "0"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := fromCgroup(files(tc.files)); got != tc.want {
				t.Fatalf("fromCgroup = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestApplyKeepsAnExplicitSetting(t *testing.T) {
	set := int64(-1)
	got := apply(func(string) string { return "512MiB" }, files(map[string]string{cgroupV2: "1073741824"}), func(n int64) int64 { set = n; return 0 })
	if got != 0 || set != -1 {
		t.Fatalf("apply with GOMEMLIMIT set changed the limit to %d (returned %d)", set, got)
	}
	got = apply(func(string) string { return "" }, files(map[string]string{cgroupV2: "1073741824"}), func(n int64) int64 { set = n; return 0 })
	if got != 1073741824/10*9 || set != got {
		t.Fatalf("apply = %d, set %d, want 90%% of the cgroup limit", got, set)
	}
}
