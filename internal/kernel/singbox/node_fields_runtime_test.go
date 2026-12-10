//go:build with_quic

package singbox

import (
	"encoding/json"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/sagernet/sing-box/option"
	singjson "github.com/sagernet/sing/common/json"
)

func TestNodeFieldsHysteriaRuntime(t *testing.T) {
	node := runtimeNode(t, "hysteria2")
	node.TLS = 1
	node.UpMbps, node.DownMbps = 20, 100
	if err := json.Unmarshal([]byte(`{"protocol_options":{"ignore_client_bandwidth":true}}`), node); err != nil {
		t.Fatal(err)
	}
	user := runtimeUser(t, 101)
	users := []model.UserSpec{user}
	cert := runtimeCertificate(t)
	cfg := config.KernelConfig{Type: "singbox", LogLevel: "fatal", ConfigDir: t.TempDir()}
	generated := mustBuildConfig(t, cfg, node, users, cert)
	data, err := json.Marshal(generated)
	if err != nil {
		t.Fatal(err)
	}
	var opts option.Options
	if err = singjson.UnmarshalContext(ProtocolContext(t.Context()), data, &opts); err != nil {
		t.Fatal(err)
	}
	if !opts.Inbounds[0].Options.(*option.Hysteria2InboundOptions).IgnoreClientBandwidth {
		t.Fatal("核心未收到忽略客户端带宽开关")
	}
	core := New(cfg)
	if err = core.Start(t.Context(), node, users, cert); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(core.Stop)
	echo := runtimeEcho(t)
	client := runtimeClient(t, node, user)
	runtimeExchange(t, runtimeDial(t, client, echo))
	next := node.Clone()
	next.ProtocolOptions = nil
	if err = core.Reload(t.Context(), next, users, cert); err != nil {
		t.Fatal(err)
	}
	runtimeExchange(t, runtimeDial(t, runtimeClient(t, next, user), echo))
}
