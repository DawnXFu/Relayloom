package targetconfig

import (
	"encoding/base64"
	"encoding/hex"
	"net/netip"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

func ValidConnection(c source.Connection) bool {
	if !validHost(c.Server) || c.Port == 0 || !safeText(c.Credential) || c.Credential == "" {
		return false
	}
	if c.Protocol == "ss" {
		switch c.Cipher {
		case "aes-128-gcm", "aes-256-gcm", "chacha20-ietf-poly1305":
			return c.TLS == nil && c.Transport == (source.Transport{}) && c.Flow == "" && c.Obfs == "" && c.ObfsSecret == ""
		}
		return false
	}
	if c.Cipher != "" || c.TLS == nil || !validTLS(*c.TLS) {
		return false
	}
	switch c.Protocol {
	case "vless":
		_, err := uuid.Parse(c.Credential)
		return err == nil && len(c.Credential) == 36 && c.Obfs == "" && c.ObfsSecret == "" && validVLESS(c)
	case "trojan":
		return c.Flow == "" && c.Obfs == "" && c.ObfsSecret == "" &&
			c.TLS.Reality == nil && c.TLS.Fingerprint == "" && plainTCP(c.Transport)
	case "hysteria2":
		return c.Flow == "" && c.Transport == (source.Transport{}) && c.TLS.Reality == nil &&
			c.TLS.Fingerprint == "" && ((c.Obfs == "" && c.ObfsSecret == "") ||
			(c.Obfs == "salamander" && c.ObfsSecret != "" && safeText(c.ObfsSecret)))
	case "anytls":
		return c.Flow == "" && c.Transport == (source.Transport{}) && c.Obfs == "" && c.ObfsSecret == "" &&
			c.TLS.Reality == nil && nonNegativeIdle(c)
	}
	return false
}

func nonNegativeIdle(c source.Connection) bool {
	for _, value := range []*int{c.IdleSessionCheckInterval, c.IdleSessionTimeout, c.MinIdleSession} {
		if value != nil && *value < 0 {
			return false
		}
	}
	return true
}

func validVLESS(c source.Connection) bool {
	t := c.Transport
	if c.Flow != "" && (c.Flow != "xtls-rprx-vision" || !plainTCP(t)) {
		return false
	}
	if r := c.TLS.Reality; r != nil {
		_, shortIDError := hex.DecodeString(r.ShortID)
		if c.TLS.Insecure || c.TLS.ServerName == "" || r.SpiderX != "" ||
			RealityKey(r.PublicKey) == "" || len(r.ShortID) > 16 || shortIDError != nil ||
			(t.Kind != "grpc" && (!plainTCP(t) || c.Flow == "")) {
			return false
		}
	}
	switch t.Kind {
	case "", "tcp":
		return plainTCP(t)
	case "ws":
		return t.ServiceName == "" && strings.HasPrefix(t.Path, "/") && safeText(t.Path) && safeText(t.Host)
	case "grpc":
		return t.Path == "" && t.Host == "" && t.ServiceName != "" && safeText(t.ServiceName)
	}
	return false
}

func plainTCP(t source.Transport) bool {
	return t == (source.Transport{}) || t == (source.Transport{Kind: "tcp"})
}

func validTLS(t source.TLS) bool {
	if t.ServerName != "" && !validHost(t.ServerName) {
		return false
	}
	switch t.Fingerprint {
	case "", "chrome", "firefox", "safari", "edge", "ios", "android", "random", "randomized":
	default:
		return false
	}
	for _, protocol := range t.ALPN {
		if protocol == "" || len(protocol) > 255 || !safeText(protocol) || strings.ContainsFunc(protocol, unicode.IsSpace) {
			return false
		}
	}
	return true
}

func RealityKey(key string) string {
	for _, encoding := range []*base64.Encoding{base64.RawURLEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.StdEncoding} {
		if decoded, err := encoding.DecodeString(key); err == nil && len(decoded) == 32 {
			return base64.RawURLEncoding.EncodeToString(decoded)
		}
	}
	return ""
}

func TLSFingerprint(t source.TLS) string {
	if t.Fingerprint == "" && t.Reality != nil {
		return "chrome"
	}
	return t.Fingerprint
}

func validHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == ""
	}
	return resources.ValidRuleAtom(resources.RuleAtom{Kind: "domain", Value: strings.TrimSuffix(host, ".")})
}

func safeText(value string) bool {
	return utf8.ValidString(value) && !strings.ContainsFunc(value, unicode.IsControl)
}
