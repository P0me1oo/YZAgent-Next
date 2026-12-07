package kernel

import (
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/P0me1oo/YZ-Agent/internal/privacy"
	"github.com/P0me1oo/YZ-Agent/internal/xhttp"
)

// ECHSpec 描述服务端 ECH 配置来源。
type ECHSpec struct {
	Enabled bool
	Key     string
	KeyPath string
}

// HasSource 报告是否提供了内联密钥或密钥文件路径。
func (e ECHSpec) HasSource() bool {
	return e.Key != "" || e.KeyPath != ""
}

// ExtractECHSpec 从 tls_settings 中提取 ECH 配置。
func ExtractECHSpec(tlsSettings map[string]any) ECHSpec {
	if tlsSettings == nil {
		return ECHSpec{}
	}
	echMap, ok := tlsSettings["ech"].(map[string]any)
	if !ok {
		return ECHSpec{}
	}
	enabled, _ := echMap["enabled"].(bool)
	if !enabled {
		return ECHSpec{}
	}
	key, _ := echMap["key"].(string)
	keyPath, _ := echMap["key_path"].(string)
	return ECHSpec{
		Enabled: true,
		Key:     key,
		KeyPath: keyPath,
	}
}

// SingBoxInbound 生成 sing-box 入站所需的 ECH 配置结构；未启用时返回 nil。
func (e ECHSpec) SingBoxInbound() map[string]any {
	if !e.Enabled {
		return nil
	}
	ech := map[string]any{"enabled": true}
	if e.Key != "" {
		ech["key"] = []string{e.Key}
	}
	if e.KeyPath != "" {
		ech["key_path"] = e.KeyPath
	}
	if !e.HasSource() {
		nlog.Core().Warn("ECH enabled but no key or key_path provided")
	}
	return ech
}

// XrayServerKeys 读取并转换 ECH 服务端密钥为 Xray 所需的 Base64 字符串。
func (e ECHSpec) XrayServerKeys() string {
	if !e.Enabled {
		return ""
	}
	var pemData []byte
	switch {
	case e.Key != "":
		pemData = []byte(e.Key)
	case e.KeyPath != "":
		data, err := privacy.ReadFile(e.KeyPath)
		if err != nil {
			nlog.Core().Warn("ECH enabled but key_path read failed", "error", err)
			return ""
		}
		pemData = data
	default:
		nlog.Core().Warn("ECH enabled but no key or key_path provided")
		return ""
	}
	return ECHPEMToBase64(pemData)
}

// ExtractECHServerKeys 从 tls_settings 提取并转换 Xray 服务端 ECH 密钥。
func ExtractECHServerKeys(tlsSettings map[string]any) string {
	return ExtractECHSpec(tlsSettings).XrayServerKeys()
}

// ECHPEMToBase64 解析 "ECH KEYS" PEM 块并返回原始字节的 Base64 编码；非 PEM 文本原样返回。
func ECHPEMToBase64(data []byte) string {
	trimmed := strings.TrimSpace(string(data))
	if !strings.Contains(trimmed, "-----") {
		return trimmed
	}
	block, _ := pem.Decode(data)
	if block == nil {
		nlog.Core().Warn("ECH key: invalid PEM data")
		return ""
	}
	if block.Type != "ECH KEYS" {
		nlog.Core().Warn("ECH key: unexpected PEM type", "expected", "ECH KEYS", "got", block.Type)
		return ""
	}
	return base64.StdEncoding.EncodeToString(block.Bytes)
}

// ServerTLSSpec 描述服务端入站 TLS 归一化参数。
type ServerTLSSpec struct {
	ServerName string
	ALPN       []string
	HasRawALPN bool
	RawALPN    any
	ECH        ECHSpec
}

// ExtractServerTLS 从节点配置提取服务端 TLS 参数（SNI、ALPN、ECH）。
func ExtractServerTLS(nc *model.NodeSpec) ServerTLSSpec {
	if nc == nil {
		return ServerTLSSpec{}
	}
	serverName := nc.ServerName
	if serverName == "" && nc.Host != "" {
		serverName = nc.Host
	}
	var spec ServerTLSSpec
	if nc.TLSSettings != nil {
		if sn, ok := nc.TLSSettings["server_name"]; ok && sn != nil {
			if text := fmt.Sprint(sn); text != "" {
				serverName = text
			}
		}
		if rawALPN, ok := nc.TLSSettings["alpn"]; ok {
			spec.HasRawALPN = true
			spec.RawALPN = rawALPN
		}
		spec.ALPN = ParseALPN(nc.TLSSettings)
		spec.ECH = ExtractECHSpec(nc.TLSSettings)
	}
	spec.ServerName = serverName
	return spec
}

// ParseALPN 从 TLS 配置中提取字符串切片形式的 ALPN 列表，兼容 []string、[]any 与单字符串。
func ParseALPN(settings map[string]any) []string {
	if settings == nil {
		return nil
	}
	if list := xhttp.ALPN(settings); len(list) > 0 {
		return list
	}
	if s, ok := settings["alpn"].(string); ok && strings.TrimSpace(s) != "" {
		return []string{strings.TrimSpace(s)}
	}
	return nil
}

// ParseShortIDs 解析 REALITY short_id 字段，兼容 string、[]string 与 []any。
func ParseShortIDs(raw any) ([]string, bool) {
	switch v := raw.(type) {
	case string:
		return []string{v}, true
	case []string:
		return CopyStrings(v), true
	case []any:
		ids := make([]string, 0, len(v))
		for _, item := range v {
			ids = append(ids, fmt.Sprintf("%v", item))
		}
		return ids, true
	default:
		return nil, false
	}
}

// ServerRealitySpec 描述服务端入站 REALITY 归一化参数。
type ServerRealitySpec struct {
	HasSettings   bool
	PrivateKey    string
	HasPrivateKey bool
	ShortIDs      []string
	HasShortIDs   bool
	ServerName    string
	HasServerName bool
	HandshakeHost string
	HandshakePort int
	HasHandshake  bool
	Dest          string
	HasDest       bool
}

// ExtractServerReality 从节点配置提取服务端 REALITY 握手、私钥与 short_id 参数。
func ExtractServerReality(nc *model.NodeSpec) ServerRealitySpec {
	if nc == nil || nc.TLSSettings == nil {
		return ServerRealitySpec{}
	}
	settings := nc.TLSSettings
	spec := ServerRealitySpec{HasSettings: true}

	if pk, ok := settings["private_key"]; ok && pk != nil {
		spec.HasPrivateKey = true
		spec.PrivateKey = fmt.Sprint(pk)
	}
	if rawSID, ok := settings["short_id"]; ok {
		if ids, parsed := ParseShortIDs(rawSID); parsed {
			spec.ShortIDs = ids
			spec.HasShortIDs = true
		}
	}

	var serverPort int
	switch p := settings["server_port"].(type) {
	case int:
		serverPort = p
	case float64:
		serverPort = int(p)
	case string:
		serverPort, _ = strconv.Atoi(p)
	}

	if sn, ok := settings["server_name"]; ok && sn != nil {
		spec.HasServerName = true
		spec.ServerName = fmt.Sprint(sn)
	}

	var rawDest string
	if dest, ok := settings["dest"]; ok && dest != nil {
		spec.HasDest = true
		rawDest = fmt.Sprintf("%v", dest)
		if host, port, ok := model.RealityOrigin(rawDest, 443); ok {
			spec.Dest = net.JoinHostPort(host, strconv.Itoa(port))
		} else {
			spec.Dest = rawDest
		}
	} else if spec.HasServerName {
		port := serverPort
		if port <= 0 {
			port = 443
		}
		spec.Dest = net.JoinHostPort(spec.ServerName, strconv.Itoa(port))
		spec.HasDest = true
	}

	originSource := rawDest
	if originSource == "" {
		originSource = spec.ServerName
	}
	if host, port, ok := model.RealityOrigin(originSource, serverPort); ok {
		spec.HandshakeHost = host
		spec.HandshakePort = port
		spec.HasHandshake = true
	}

	return spec
}

// RelayClientTLSSpec 描述中转入口连接落地时的客户端 TLS / REALITY 参数。
type RelayClientTLSSpec struct {
	Mode        int // 0=无, 1=TLS, 2=REALITY
	ServerName  string
	RawSNI      any
	Certificate string
	ALPN        []string
	RawALPN     any
	ECHConfig   string
	Fingerprint string
	PublicKey   string
	RawPubKey   any
	ShortID     string
	RawShortID  any
}

// ExtractRelayClientTLS 从中转代理配置提取客户端 TLS / REALITY 归一化参数。
func ExtractRelayClientTLS(p *model.RelayProxyConfig) RelayClientTLSSpec {
	if p == nil || p.TLS == 0 {
		return RelayClientTLSSpec{}
	}
	settings := p.TLSSettings
	if p.TLS == 2 {
		settings = p.RealitySettings
	}
	spec := RelayClientTLSSpec{
		Mode:        p.TLS,
		ServerName:  stringMapValue(settings, "server_name"),
		RawSNI:      settings["server_name"],
		Fingerprint: stringMapValue(settings, "fingerprint"),
	}
	switch p.TLS {
	case 1:
		spec.Certificate = stringMapValue(settings, "certificate")
		spec.ALPN = ParseALPN(settings)
		spec.RawALPN = settings["alpn"]
		spec.ECHConfig = stringMapValue(settings, "ech_config")
	case 2:
		spec.PublicKey = stringMapValue(settings, "public_key")
		spec.RawPubKey = settings["public_key"]
		spec.RawShortID = settings["short_id"]
		if ids, ok := ParseShortIDs(settings["short_id"]); ok && len(ids) > 0 {
			spec.ShortID = ids[0]
			if spec.RawShortID == nil {
				spec.RawShortID = ids[0]
			}
		}
		if spec.Fingerprint == "" {
			spec.Fingerprint = "chrome"
		}
	}
	return spec
}

func stringMapValue(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, _ := m[key].(string)
	return v
}
