package kernel

import (
	"encoding/base64"
	"encoding/pem"
	"reflect"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/model"
)

func TestDeriveSS2022UserKeyZeroPadsShortCredentials(t *testing.T) {
	size16, ok := SS2022KeySize("2022-blake3-aes-128-gcm")
	if !ok || size16 != 16 {
		t.Fatalf("aes-128 size = (%d, %v), want (16, true)", size16, ok)
	}
	size32, ok := SS2022KeySize("2022-blake3-aes-256-gcm")
	if !ok || size32 != 32 {
		t.Fatalf("aes-256 size = (%d, %v), want (32, true)", size32, ok)
	}
	if _, ok := SS2022KeySize("aes-256-gcm"); ok {
		t.Fatal("non-2022 cipher should return ok=false")
	}

	shortKey := DeriveSS2022UserKey("short-id", 32)
	raw, err := base64.StdEncoding.DecodeString(shortKey)
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	if len(raw) != 32 {
		t.Fatalf("decoded short key len = %d, want 32", len(raw))
	}
	if string(raw[:8]) != "short-id" {
		t.Fatalf("key prefix = %q, want short-id", string(raw[:8]))
	}
	for i := 8; i < 32; i++ {
		if raw[i] != 0 {
			t.Fatalf("expected zero padding at byte %d, got %d", i, raw[i])
		}
	}

	longUUID := "550e8400-e29b-41d4-a716-446655440000"
	raw16, err := base64.StdEncoding.DecodeString(DeriveSS2022UserKey(longUUID, 16))
	if err != nil || string(raw16) != longUUID[:16] {
		t.Fatalf("16-byte key mismatch: %q err=%v", string(raw16), err)
	}
}

func TestParsePanelRouteClassification(t *testing.T) {
	parsed, ok, err := ParsePanelRoute(model.RouteRule{
		ID:          7,
		Action:      "block",
		Match:       []string{"*.example.com", "full:api.example.com", "geosite:cn", "1.1.1.1", "10.0.0.0/8", "geoip:private"},
		Protocols:   []string{"bittorrent"},
		Ports:       []string{"80", "8000-8080"},
		Networks:    []string{"tcp"},
		ActionValue: "",
	})
	if err != nil || !ok {
		t.Fatalf("ParsePanelRoute failed: ok=%v err=%v", ok, err)
	}
	if !reflect.DeepEqual(parsed.FullDomains, []string{"api.example.com"}) {
		t.Fatalf("FullDomains = %#v", parsed.FullDomains)
	}
	if !reflect.DeepEqual(parsed.SuffixDomains, []string{"example.com"}) {
		t.Fatalf("SuffixDomains = %#v", parsed.SuffixDomains)
	}
	if !reflect.DeepEqual(parsed.SingBoxCIDRs, []string{"1.1.1.1/32", "10.0.0.0/8"}) {
		t.Fatalf("SingBoxCIDRs = %#v", parsed.SingBoxCIDRs)
	}
	if !reflect.DeepEqual(parsed.XrayDomains, []string{"geosite:cn", "domain:example.com", "full:api.example.com"}) {
		t.Fatalf("XrayDomains = %#v", parsed.XrayDomains)
	}
	if !reflect.DeepEqual(parsed.XrayIPs, []string{"1.1.1.1", "10.0.0.0/8", "geoip:private"}) {
		t.Fatalf("XrayIPs = %#v", parsed.XrayIPs)
	}
	ports, ranges := SplitPortSpecs(parsed.Conditions.Ports)
	if !reflect.DeepEqual(ports, []int{80}) || !reflect.DeepEqual(ranges, []string{"8000:8080"}) {
		t.Fatalf("SplitPortSpecs = (%#v, %#v)", ports, ranges)
	}
}

func TestExtractServerRealityShortIDVariantsAndECH(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  any
		want []string
	}{
		{name: "string", raw: "0123abcd", want: []string{"0123abcd"}},
		{name: "string slice", raw: []string{"aa", "bb"}, want: []string{"aa", "bb"}},
		{name: "any slice", raw: []any{"cc", "dd"}, want: []string{"cc", "dd"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := ExtractServerReality(&model.NodeSpec{
				TLS: 2,
				TLSSettings: map[string]any{
					"private_key": "pk",
					"server_name": "www.example.com",
					"server_port": "8443",
					"short_id":    tc.raw,
				},
			})
			if !spec.HasShortIDs || !reflect.DeepEqual(spec.ShortIDs, tc.want) {
				t.Fatalf("ShortIDs = %#v (has=%v), want %#v", spec.ShortIDs, spec.HasShortIDs, tc.want)
			}
			if !spec.HasHandshake || spec.HandshakeHost != "www.example.com" || spec.HandshakePort != 8443 {
				t.Fatalf("Handshake = (%s, %d, %v)", spec.HandshakeHost, spec.HandshakePort, spec.HasHandshake)
			}
			if spec.Dest != "www.example.com:8443" {
				t.Fatalf("Dest = %q, want www.example.com:8443", spec.Dest)
			}
		})
	}

	rawBytes := []byte{1, 2, 3, 4}
	pemData := pem.EncodeToMemory(&pem.Block{Type: "ECH KEYS", Bytes: rawBytes})
	if got := ECHPEMToBase64(pemData); got != base64.StdEncoding.EncodeToString(rawBytes) {
		t.Fatalf("ECHPEMToBase64 = %q", got)
	}

	relaySpec := ExtractRelayClientTLS(&model.RelayProxyConfig{
		TLS: 2,
		RealitySettings: map[string]any{
			"server_name": "edge.example.com",
			"public_key":  "pub",
			"short_id":    []string{"deadbeef"},
		},
	})
	if relaySpec.Fingerprint != "chrome" || relaySpec.ShortID != "deadbeef" {
		t.Fatalf("RelayClientTLSSpec = %+v", relaySpec)
	}
}
