package panel

import (
	"encoding/json"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/model"
)

func TestNodeSpec_UnmarshalWithPaddingSchemeVariants(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "array",
			input: `{"protocol":"anytls","server_port":443,"padding_scheme":["stop=8","0=30-30","1=100-400"]}`,
			want:  "stop=8\n0=30-30\n1=100-400",
		},
		{
			name:  "string",
			input: `{"protocol":"anytls","server_port":443,"padding_scheme":"stop=8\n0=30-30"}`,
			want:  "stop=8\n0=30-30",
		},
		{
			name:  "empty_array",
			input: `{"protocol":"anytls","server_port":443,"padding_scheme":[]}`,
			want:  "",
		},
		{
			name:  "null",
			input: `{"protocol":"anytls","server_port":443,"padding_scheme":null}`,
			want:  "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var nc model.NodeSpec
			if err := json.Unmarshal([]byte(tc.input), &nc); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if nc.Protocol != "anytls" {
				t.Errorf("protocol: got %q, want %q", nc.Protocol, "anytls")
			}
			if nc.PaddingScheme != tc.want {
				t.Errorf("padding_scheme: got %q, want %q", nc.PaddingScheme, tc.want)
			}
		})
	}
}

func TestNodeSpec_UnmarshalFullPanelResponse(t *testing.T) {
	input := `{
		"protocol": "shadowsocks",
		"listen_ip": "0.0.0.0",
		"server_port": 111,
		"cipher": "aes-128-gcm",
		"network": null,
		"networkSettings": null,
		"server_name": "",
		"base_config": {
			"push_interval": 60,
			"pull_interval": 60
		}
	}`
	var nc model.NodeSpec
	if err := json.Unmarshal([]byte(input), &nc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if nc.Protocol != "shadowsocks" || nc.ServerPort != 111 || nc.Cipher != "aes-128-gcm" {
		t.Errorf("unexpected decoded spec: %+v", nc)
	}
}
