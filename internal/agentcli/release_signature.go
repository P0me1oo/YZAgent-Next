package agentcli

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
)

// releasePublicKeyPEM 保存官方发布签名公钥（支持标准 Ed25519 PKIX PEM 或其单行 Base64 编码）。
// 由工作流在构建阶段从发布私钥自动推导并通过链接参数注入；为空时拒绝未验证签名的在线升级。
var releasePublicKeyPEM = ""

func parseReleasePublicKey(rawPEM string) (ed25519.PublicKey, error) {
	trimmed := strings.TrimSpace(rawPEM)
	if trimmed == "" {
		return nil, errors.New("尚未配置官方发布签名公钥，已停止在线升级")
	}
	if !strings.HasPrefix(trimmed, "-----BEGIN ") {
		if decoded, err := base64.StdEncoding.DecodeString(trimmed); err == nil {
			trimmed = strings.TrimSpace(string(decoded))
		}
	}
	block, rest := pem.Decode([]byte(trimmed))
	if block == nil || len(strings.TrimSpace(string(rest))) != 0 || block.Type != "PUBLIC KEY" {
		return nil, errors.New("官方发布签名公钥格式无效")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("解析官方发布签名公钥失败：%w", err)
	}
	pub, ok := parsed.(ed25519.PublicKey)
	if !ok || len(pub) != ed25519.PublicKeySize {
		return nil, errors.New("官方发布签名公钥必须是 Ed25519 公钥")
	}
	return pub, nil
}

func verifyReleaseSignature(checksums, signatureText []byte, rawPublicKeyPEM string) error {
	pub, err := parseReleasePublicKey(rawPublicKeyPEM)
	if err != nil {
		return err
	}
	if len(checksums) == 0 || !checksumLinePattern.Match(checksums) {
		return errors.New("发布校验清单内容无效")
	}
	compact := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		default:
			return r
		}
	}, string(signatureText))
	if compact == "" {
		return errors.New("发布签名文件为空")
	}
	sig, err := base64.StdEncoding.DecodeString(compact)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return errors.New("发布签名文件格式无效")
	}
	if !ed25519.Verify(pub, checksums, sig) {
		return errors.New("发布校验清单的数字签名验证失败，文件可能被篡改或与官方公钥不匹配")
	}
	return nil
}
