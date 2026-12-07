package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/cert"
	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/controlplane"
	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
)

func certificateService(t *testing.T) (*Service, *fakeKernel) {
	t.Helper()
	k := &fakeKernel{}
	s := newTestService(k)
	s.cfg.Cert = config.CertConfig{CertMode: "self", Domain: "renew.example.test", CertDir: t.TempDir()}
	node := &model.NodeSpec{Protocol: "vless", ServerPort: 10001}
	s.runtime.lastUsers = []model.UserSpec{{ID: 1, UUID: "00000000-0000-4000-8000-000000000001"}}
	if !s.applyConfigUpdate(t.Context(), node, computeConfigHash(node)) {
		t.Fatal(s.runtime.err)
	}
	t.Cleanup(s.runtime.cert.Stop)
	return s, k
}

// 模拟已经签发并发布的新材料；重配仍读取同一域名的新完整证书组。
func replaceServiceCertificate(t *testing.T, s *Service) kernel.TLSCert {
	t.Helper()
	cfg := s.cfg.Cert
	cfg.CertDir = t.TempDir()
	next := cert.NewManager(cfg)
	if err := next.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer next.Stop()
	material := next.TLSCert()
	data, err := json.Marshal(map[string]any{
		"cert": material.CertPEM, "key": material.KeyPEM, "mode": "self",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.cfg.Cert.CertDir, "cert-pair.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if changed, err := s.runtime.cert.Reconfigure(t.Context(), s.cfg.Cert); err != nil || !changed {
		t.Fatalf("failed to publish replacement certificate: changed=%t, err=%v", changed, err)
	}
	return material
}

func TestCertificateRenewalAppliesWithoutPanelPolling(t *testing.T) {
	for _, name := range []string{"offline panel", "standalone"} {
		t.Run(name, func(t *testing.T) {
			s, k := certificateService(t)
			if name == "standalone" {
				s.cp = controlplane.NewLocalControlPlane(s.cfg)
			} else {
				s.cp = &certRenewalPollSource{pollErr: errors.New("panel unavailable")}
			}
			expected := replaceServiceCertificate(t, s)
			renewed := true
			s.runtime.certRenewed = func() bool { value := renewed; renewed = false; return value }
			s.applyCertificateRenewal(t.Context())
			if k.reloadCalls != 1 || s.runtime.applied.TLSHash != tlsMaterialHash(expected) {
				t.Fatal("renewed certificate was not loaded independently of the panel")
			}
			s.runtime.certRenewed = func() bool { return true }
			s.applyCertificateRenewal(t.Context())
			if k.reloadCalls != 1 {
				t.Fatal("duplicate local notification reloaded unchanged material")
			}
		})
	}
}

func TestRenewalDuringCoreReloadDoesNotMarkNewerMaterialApplied(t *testing.T) {
	s, k := certificateService(t)
	first := replaceServiceCertificate(t, s)
	var second kernel.TLSCert
	k.onReload = func(applied kernel.TLSCert) {
		if tlsMaterialHash(applied) != tlsMaterialHash(first) {
			t.Fatal("unexpected first reload material")
		}
		k.onReload = nil
		second = replaceServiceCertificate(t, s)
	}
	s.runtime.certRenewed = func() bool { return true }
	s.applyCertificateRenewal(t.Context())
	if s.runtime.applied.TLSHash != tlsMaterialHash(first) || s.currentTLSHash() != tlsMaterialHash(second) {
		t.Fatal("material published during reload was incorrectly marked as loaded")
	}
	s.applyCertificateRenewal(t.Context())
	if k.reloadCalls != 2 || s.runtime.applied.TLSHash != tlsMaterialHash(second) {
		t.Fatal("newer material did not get its own reload")
	}
}

func TestCertificateRenewalPreservesCancellationAndFailedState(t *testing.T) {
	s, k := certificateService(t)
	replaceServiceCertificate(t, s)
	s.runtime.certRenewed = func() bool { return true }
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s.applyCertificateRenewal(ctx)
	if k.reloadCalls != 0 {
		t.Fatal("canceled node reloaded its core")
	}
	k.reloadErr = errors.New("test reload failure")
	s.applyCertificateRenewal(t.Context())
	if k.running || s.runtime.err == nil || k.reloadCalls != 1 {
		t.Fatal("failed certificate reload must stop the node and retain its failure")
	}
	s.applyCertificateRenewal(t.Context())
	if k.reloadCalls != 1 || k.running {
		t.Fatal("duplicate notification retried the same failed material")
	}
}

func TestFailedReloadDoesNotBlockNewerUnattemptedCertificate(t *testing.T) {
	s, k := certificateService(t)
	first := replaceServiceCertificate(t, s)
	var second kernel.TLSCert
	k.onReload = func(kernel.TLSCert) {
		k.onReload = nil
		second = replaceServiceCertificate(t, s)
	}
	k.reloadErr = errors.New("first certificate reload failed")
	s.runtime.certRenewed = func() bool { return true }
	s.applyCertificateRenewal(t.Context())
	if s.runtime.failedHash != runtimeAttemptHash(s.runtime.lastConfig, s.runtime.lastUsers, first) {
		t.Fatal("failure recorded a certificate that the core never attempted")
	}
	s.applyCertificateRenewal(t.Context())
	if !k.running || s.runtime.err != nil || s.runtime.applied.TLSHash != tlsMaterialHash(second) {
		t.Fatal("new certificate was blocked by an older failed attempt")
	}
}
