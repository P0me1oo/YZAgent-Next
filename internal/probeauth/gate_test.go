package probeauth

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestGateConfinesProbeRound(t *testing.T) {
	var gate Gate
	var closed atomic.Int32
	register := func(network, source, dest string) error {
		_, err := gate.Admit(network, source, dest, func() { closed.Add(1) })
		return err
	}
	if err := register("tcp", "127.0.0.1", "1.1.1.1:443"); !errors.Is(err, ErrDenied) {
		t.Fatal("default gate open")
	}
	end, err := gate.Begin(t.Context(), []string{"1.1.1.1:443"}, []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, network, source, dest string }{
		{"udp", "udp", "127.0.0.1", "1.1.1.1:443"}, {"other source", "tcp", "127.0.0.2", "1.1.1.1:443"},
		{"other destination", "tcp", "127.0.0.1", "8.8.8.8:443"}, {"other port", "tcp", "127.0.0.1", "1.1.1.1:80"},
		{"domain", "tcp", "127.0.0.1", "example.com:443"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := register(tc.network, tc.source, tc.dest); !errors.Is(err, ErrDenied) {
				t.Fatal("request escaped grant")
			}
		})
	}
	for range 2 {
		if err := register("tcp", "127.0.0.1", "1.1.1.1:443"); err != nil {
			t.Fatal(err)
		}
	}
	end()
	end()
	gate.Reset()
	if closed.Load() != 2 {
		t.Fatalf("closed=%d want 2", closed.Load())
	}
	if gate.AllowsSource("127.0.0.1") {
		t.Fatal("source survived round")
	}
	if err := register("tcp", "127.0.0.1", "1.1.1.1:443"); !errors.Is(err, ErrDenied) {
		t.Fatal("grant survived round")
	}
}

func TestGateDeadlineAndReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var gate Gate
		var closed atomic.Int32
		end, err := gate.Begin(t.Context(), []string{"1.1.1.1:443"}, []string{"127.0.0.1"})
		if err != nil {
			t.Fatal(err)
		}
		defer end()
		_, err = gate.Admit("tcp", "127.0.0.1", "1.1.1.1:443", func() { closed.Add(1) })
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(MaxDuration)
		synctest.Wait()
		if closed.Load() != 1 || gate.AllowsSource("127.0.0.1") {
			t.Fatal("maximum lifetime was not enforced")
		}
		first, _ := gate.Begin(t.Context(), []string{"1.1.1.1:443"}, []string{"127.0.0.1"})
		_, err = gate.Admit("tcp", "127.0.0.1", "1.1.1.1:443", func() { closed.Add(1) })
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		second, _ := gate.Begin(ctx, []string{"8.8.8.8:443"}, []string{"127.0.0.2"})
		defer second()
		first()
		if closed.Load() != 2 || !gate.AllowsSource("127.0.0.2") {
			t.Fatal("replacement grant lost or previous connection retained")
		}
		cancel()
		synctest.Wait()
		if gate.AllowsSource("127.0.0.2") {
			t.Fatal("cancellation not enforced")
		}
	})
}

func TestGateConcurrentRoundChanges(t *testing.T) {
	var gate Gate
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 100 {
				end, err := gate.Begin(t.Context(), []string{"1.1.1.1:443"}, []string{"127.0.0.1"})
				if err != nil {
					t.Error(err)
					return
				}
				release, err := gate.Admit("tcp", "127.0.0.1", "1.1.1.1:443", func() {})
				if err == nil {
					release()
				}
				end()
				gate.Reset()
			}
		})
	}
	wg.Wait()
	if gate.AllowsSource("127.0.0.1") {
		t.Fatal("completed rounds left authorization active")
	}
}

func TestGateTrackConnClosesBlockedReadAndReleases(t *testing.T) {
	var gate Gate
	end, err := gate.Begin(t.Context(), []string{"1.1.1.1:443"}, []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	local, remote := net.Pipe()
	defer remote.Close()
	conn, err := gate.TrackConn("tcp", "127.0.0.1", "1.1.1.1:443", local)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := conn.Read(make([]byte, 1)); done <- err }()
	end()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("revoked read succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("revocation did not unblock socket read")
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
}
