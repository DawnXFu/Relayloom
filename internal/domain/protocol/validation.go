// Package protocol holds protocol-level rules shared by input parsing,
// target compilation and probe generation. Keeping them in the domain layer
// lets adapters agree on what a valid connection is without importing one
// another.
package protocol

import (
	"encoding/base64"
	"encoding/hex"
	"net/netip"
	"strings"
	"unicode"
	"unicode/utf8"

	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

// Probe constants are part of the generated configuration contract: the input
// parser accepts the same health-check values the target compilers emit.
const (
	ProbeURL             = "https://www.gstatic.com/generate_204"
	ProbeIntervalSeconds = 300
	ProbeToleranceMS     = 50
)

// ValidConnection reports whether a connection can be compiled for every
// supported target. It is deliberately stricter than structural parsing: a
// field that one target silently ignores makes the node invalid here.
func ValidConnection(c source.Connection) bool {
	if !ValidHost(c.Server) || c.Port == 0 || !SafeText(c.Credential) || c.Credential == "" {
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
		_, ok := ParseUUID(c.Credential)
		return ok && c.Obfs == "" && c.ObfsSecret == "" && validVLESS(c)
	case "trojan":
		return c.Flow == "" && c.Obfs == "" && c.ObfsSecret == "" &&
			c.TLS.Reality == nil && c.TLS.Fingerprint == "" && plainTCP(c.Transport)
	case "hysteria2":
		return c.Flow == "" && c.Transport == (source.Transport{}) && c.TLS.Reality == nil &&
			c.TLS.Fingerprint == "" && ((c.Obfs == "" && c.ObfsSecret == "") ||
			(c.Obfs == "salamander" && c.ObfsSecret != "" && SafeText(c.ObfsSecret)))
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
		return t.ServiceName == "" && strings.HasPrefix(t.Path, "/") && SafeText(t.Path) && SafeText(t.Host)
	case "grpc":
		return t.Path == "" && t.Host == "" && t.ServiceName != "" && SafeText(t.ServiceName)
	}
	return false
}

func plainTCP(t source.Transport) bool {
	return t == (source.Transport{}) || t == (source.Transport{Kind: "tcp"})
}

func validTLS(t source.TLS) bool {
	if t.ServerName != "" && !ValidHost(t.ServerName) {
		return false
	}
	switch t.Fingerprint {
	case "", "chrome", "firefox", "safari", "edge", "ios", "android", "random", "randomized":
	default:
		return false
	}
	for _, protocol := range t.ALPN {
		if protocol == "" || len(protocol) > 255 || !SafeText(protocol) || strings.ContainsFunc(protocol, unicode.IsSpace) {
			return false
		}
	}
	return true
}

// RealityKey normalizes a base64 Reality public key to unpadded URL base64.
func RealityKey(key string) string {
	for _, encoding := range []*base64.Encoding{base64.RawURLEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.StdEncoding} {
		if decoded, err := encoding.DecodeString(key); err == nil && len(decoded) == 32 {
			return base64.RawURLEncoding.EncodeToString(decoded)
		}
	}
	return ""
}

// TLSFingerprint returns the effective uTLS fingerprint.
func TLSFingerprint(t source.TLS) string {
	if t.Fingerprint == "" && t.Reality != nil {
		return "chrome"
	}
	return t.Fingerprint
}

// ValidHost accepts an IP literal or a valid domain name.
func ValidHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == ""
	}
	return resources.ValidRuleAtom(resources.RuleAtom{Kind: "domain", Value: strings.TrimSuffix(host, ".")})
}

// SafeText reports whether value is valid UTF-8 without control characters.
func SafeText(value string) bool {
	return utf8.ValidString(value) && !strings.ContainsFunc(value, unicode.IsControl)
}

// ParseUUID validates a canonical 36-character UUID and returns its lowercase
// form. It replaces a third-party UUID parser so the domain layer keeps no
// third-party dependencies.
func ParseUUID(value string) (string, bool) {
	if len(value) != 36 || value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' {
		return "", false
	}
	if _, err := hex.DecodeString(strings.ReplaceAll(value, "-", "")); err != nil {
		return "", false
	}
	return strings.ToLower(value), true
}
