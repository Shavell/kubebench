// Package memlimit sets the Go runtime's soft memory limit from the
// container's cgroup memory limit, so the garbage collector works harder
// before the process reaches the limit instead of being killed at it.
package memlimit

import (
	"os"
	"runtime/debug"
	"strconv"
	"strings"
)

const (
	cgroupV2 = "/sys/fs/cgroup/memory.max"
	cgroupV1 = "/sys/fs/cgroup/memory/memory.limit_in_bytes"
	// cgroup v1 reports "no limit" as a huge page-aligned number.
	noLimitV1 = int64(1) << 62
)

// Apply sets the soft memory limit to 90% of the cgroup memory limit unless
// GOMEMLIMIT is set or there is no limit. It returns the limit it set, or 0.
func Apply() int64 {
	return apply(os.Getenv, os.ReadFile, debug.SetMemoryLimit)
}

func apply(getenv func(string) string, read func(string) ([]byte, error), set func(int64) int64) int64 {
	if getenv("GOMEMLIMIT") != "" {
		return 0
	}
	limit := fromCgroup(read)
	if limit > 0 {
		set(limit)
	}
	return limit
}

// fromCgroup returns 90% of the cgroup memory limit, or 0 without one.
func fromCgroup(read func(string) ([]byte, error)) int64 {
	for _, file := range []string{cgroupV2, cgroupV1} {
		data, err := read(file)
		if err != nil {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
		if err != nil || n <= 0 || n >= noLimitV1 {
			return 0
		}
		return n / 10 * 9
	}
	return 0
}
