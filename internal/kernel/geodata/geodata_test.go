package geodata

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testTransport func(*http.Request) (*http.Response, error)

func (f testTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func setDownloadTransport(t *testing.T, transport testTransport) {
	t.Helper()
	previous := httpClient
	httpClient = &http.Client{Transport: transport}
	t.Cleanup(func() { httpClient = previous })
}

func downloadResponse(data string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(data))}
}

func TestEnsureContextIsolatesWarmCacheAndOtherDirectories(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	setDownloadTransport(t, func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}
		return downloadResponse("fixture data"), nil
	})
	cold, warm, independent := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(warm, "geoip.dat"), []byte("cached"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- EnsureContext(ctx, cold, true, false) }()
	<-started
	for _, dir := range []string{warm, independent} {
		if err := EnsureContext(ctx, dir, true, false); err != nil {
			close(release)
			<-done
			t.Fatalf("unrelated directory blocked behind another download: %v", err)
		}
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("unexpected download count %d", calls.Load())
	}
}

func TestEnsureContextSharesOneDownloadAndCancelsWaiters(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	setDownloadTransport(t, func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
			return downloadResponse("fixture data"), nil
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	})
	dir := t.TempDir()
	done := make(chan error, 1)
	go func() { done <- EnsureContext(t.Context(), dir, true, false) }()
	<-started
	waiting, stop := context.WithTimeout(t.Context(), 20*time.Millisecond)
	err := EnsureContext(waiting, dir, true, false)
	stop()
	if !errors.Is(err, context.DeadlineExceeded) {
		close(release)
		<-done
		t.Fatalf("waiting download did not cancel: %v", err)
	}
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if err := EnsureContext(t.Context(), dir, true, false); err != nil {
				t.Error(err)
			}
		})
	}
	close(release)
	if err := <-done; err != nil {
		t.Error(err)
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("concurrent preparation downloaded %d copies", calls.Load())
	}
	downloads.mu.Lock()
	defer downloads.mu.Unlock()
	if len(downloads.files) != 0 {
		t.Fatal("completed preparation retained per-file locks")
	}
}

func TestEnsureContextCancelsDownloadAndAllowsRetry(t *testing.T) {
	started := make(chan struct{})
	var calls atomic.Int32
	setDownloadTransport(t, func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return downloadResponse("retry data"), nil
	})
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- EnsureContext(ctx, dir, true, false) }()
	<-started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("active download ignored cancellation: %v", err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 {
		t.Fatalf("canceled download left partial files: %v, %v", files, err)
	}
	if err := EnsureContext(t.Context(), dir, true, false); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "geoip.dat"))
	if err != nil || string(data) != "retry data" {
		t.Fatal("retry did not publish the complete file")
	}
}

type interruptedBody struct {
	ctx     context.Context
	waiting chan struct{}
	wrote   bool
}

func (b *interruptedBody) Read(data []byte) (int, error) {
	if !b.wrote {
		b.wrote = true
		return copy(data, "partial data"), nil
	}
	close(b.waiting)
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

func (*interruptedBody) Close() error { return nil }

func TestCanceledBodyPreservesExistingDataAndCleansTemporaryFile(t *testing.T) {
	waiting := make(chan struct{})
	setDownloadTransport(t, func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK, Header: make(http.Header),
			Body: &interruptedBody{ctx: r.Context(), waiting: waiting},
		}, nil
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "geoip.dat")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- atomicDownload(ctx, path, "https://download.example.test/geoip.dat") }()
	<-waiting
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted transfer did not return cancellation: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "original" {
		t.Fatal("interrupted transfer replaced the existing database")
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 || files[0].Name() != "geoip.dat" {
		t.Fatalf("interrupted transfer retained temporary files: %v, %v", files, err)
	}
}
