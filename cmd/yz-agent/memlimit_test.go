package main

import (
	"math"
	"testing"
)

func TestParseMemLimit(t *testing.T) {
	validCases := []struct {
		input string
		want  int64
	}{
		{"1", 1},
		{"1048576", 1048576},
		{"512B", 512},
		{"512b", 512},
		{"64KB", 64_000},
		{"64kb", 64_000},
		{"512MB", 512_000_000},
		{"512mb", 512_000_000},
		{"2GB", 2_000_000_000},
		{"2gb", 2_000_000_000},
		{"3TB", 3_000_000_000_000},
		{"4KiB", 4 << 10},
		{"4kib", 4 << 10},
		{"256MiB", 256 << 20},
		{" 256 MiB ", 256 << 20},
		{"2GiB", 2 << 30},
		{"1TiB", 1 << 40},
		{"8388607TiB", 8388607 << 40},
		{"9223372TB", 9_223_372_000_000_000_000},
		{"9223372036854775807", math.MaxInt64},
		{"9223372036854775807B", math.MaxInt64},
	}
	for _, tc := range validCases {
		got, err := parseMemLimit(tc.input)
		if err != nil {
			t.Fatalf("parseMemLimit(%q) unexpected error: %v", tc.input, err)
		}
		if got != tc.want {
			t.Fatalf("parseMemLimit(%q) = %d, want %d", tc.input, got, tc.want)
		}
	}

	invalidCases := []string{
		"",
		"   ",
		"B",
		"MB",
		"MiB",
		"0",
		"0B",
		"0MB",
		"0MiB",
		"-1",
		"-512B",
		"-512MB",
		"-2GiB",
		"+512MB",
		"+1024",
		"512M",
		"512K",
		"512G",
		"512Gi",
		"512.5MB",
		"512_000B",
		"512MBextra",
		"512 extra MB",
		"0x100",
		"abc",
		"8388608TiB",
		"9223373TB",
		"9223372036854775808",
		"99999999999999999999999999MiB",
	}
	for _, input := range invalidCases {
		if got, err := parseMemLimit(input); err == nil {
			t.Fatalf("parseMemLimit(%q) = %d, want error", input, got)
		}
	}
}
