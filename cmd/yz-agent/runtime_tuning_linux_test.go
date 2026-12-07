//go:build linux

package main

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestTransparentHugePagesDisabledAtInit(t *testing.T) {
	got, err := unix.PrctlRetInt(unix.PR_GET_THP_DISABLE, 0, 0, 0, 0)
	if err != nil {
		t.Fatalf("PR_GET_THP_DISABLE: %v", err)
	}
	if got != 1 {
		t.Fatalf("PR_GET_THP_DISABLE = %d, want 1", got)
	}
}
