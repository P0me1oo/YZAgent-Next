package cert

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"sync/atomic"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/caddyserver/certmagic"
)

type recoveryIssuer struct {
	calls   atomic.Int32
	fail    bool
	started chan struct{}
}

type recoveryStorage struct {
	certmagic.Storage
	unlocked chan struct{}
}

func (s *recoveryStorage) Unlock(ctx context.Context, name string) error {
	err := s.Storage.Unlock(ctx, name)
	select {
	case s.unlocked <- struct{}{}:
	default:
	}
	return err
}

func (i *recoveryIssuer) IssuerKey() string { return "local-recovery-test" }

func (i *recoveryIssuer) Issue(ctx context.Context, csr *x509.CertificateRequest) (*certmagic.IssuedCertificate, error) {
	count := i.calls.Add(1)
	if i.started != nil {
		select {
		case i.started <- struct{}{}:
		default:
		}
	}
	if i.fail {
		return nil, errors.New("test issuer unavailable")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	signingKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(int64(count + 10)),
		Subject:      pkix.Name{CommonName: csr.DNSNames[0]},
		DNSNames:     csr.DNSNames,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(90 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, csr.PublicKey, signingKey)
	if err != nil {
		return nil, err
	}
	return &certmagic.IssuedCertificate{
		Certificate: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
	}, nil
}

func seedRecoveryCertificate(t *testing.T, storage certmagic.Storage, issuer, domain string, validFor time.Duration) {
	t.Helper()
	certPEM, keyPEM := generateSelfSignedPair(t, domain)
	block, _ := pem.Decode(certPEM)
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	keyBlock, _ := pem.Decode(keyPEM)
	key, err := x509.ParseECPrivateKey(keyBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	leaf.NotBefore, leaf.NotAfter = time.Now().Add(-90*24*time.Hour), time.Now().Add(validFor)
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	for path, data := range map[string][]byte{
		certmagic.StorageKeys.SiteCert(issuer, domain):       certPEM,
		certmagic.StorageKeys.SitePrivateKey(issuer, domain): keyPEM,
		certmagic.StorageKeys.SiteMeta(issuer, domain):       []byte(`{}`),
	} {
		if err := storage.Store(t.Context(), path, data); err != nil {
			t.Fatal(err)
		}
	}
}

func TestManageACMERecoversExpiredCacheBeforeLoading(t *testing.T) {
	for _, test := range []struct {
		name       string
		seed       bool
		expired    bool
		nearExpiry bool
		fail       bool
		calls      int32
	}{
		{name: "first issuance", calls: 1},
		{name: "valid cache", seed: true},
		{name: "valid expiring cache with unavailable issuer", seed: true, nearExpiry: true, fail: true},
		{name: "expired cache", seed: true, expired: true, calls: 1},
		{name: "renewal failure then recovery", seed: true, expired: true, fail: true, calls: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			const domain = "recovery.example.test"
			storage := &recoveryStorage{Storage: &certmagic.FileStorage{Path: t.TempDir()}, unlocked: make(chan struct{}, 1)}
			issuer := &recoveryIssuer{fail: test.fail, started: make(chan struct{}, 1)}
			if test.seed {
				validFor := 90 * 24 * time.Hour
				if test.expired {
					validFor = -time.Hour
				}
				if test.nearExpiry {
					validFor = time.Hour
				}
				seedRecoveryCertificate(t, storage, issuer.IssuerKey(), domain, validFor)
			}
			manager := NewManager(config.CertConfig{CertMode: "http", CertDir: t.TempDir(), Domain: domain})
			start := func() error {
				ctx, cancel := context.WithCancel(t.Context())
				var magic *certmagic.Config
				cache := certmagic.NewCache(certmagic.CacheOptions{
					GetConfigForCert: func(certmagic.Certificate) (*certmagic.Config, error) { return magic, nil },
				})
				defer cache.Stop()
				defer cancel()
				magic = certmagic.New(cache, certmagic.Config{
					Storage: storage, Issuers: []certmagic.Issuer{issuer}, DisableARI: true,
					OCSP: certmagic.OCSPConfig{DisableStapling: true},
				})
				err := manager.manageACME(ctx, magic, domain)
				if test.nearExpiry && err == nil {
					select {
					case <-issuer.started:
					case <-time.After(5 * time.Second):
						t.Fatal("background renewal did not start")
					}
					cancel()
					select {
					case <-storage.unlocked:
					case <-time.After(5 * time.Second):
						t.Fatal("background renewal did not release storage")
					}
				}
				return err
			}
			err := start()
			if !test.nearExpiry && issuer.calls.Load() != test.calls {
				t.Fatalf("issuance count = %d, want %d", issuer.calls.Load(), test.calls)
			}
			if test.fail && test.expired {
				if err == nil || manager.HasCert() {
					t.Fatal("failed renewal must not publish expired material")
				}
				issuer.fail = false
				err = start()
			}
			if err != nil {
				t.Fatal(err)
			}
			material := manager.TLSCert()
			if err := validateCertificate(material.CertPEM, material.KeyPEM, domain); err != nil {
				t.Fatalf("recovered material is not usable: %v", err)
			}
		})
	}
}
