package detection

import (
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

const (
	NotTested     = "not_tested"
	Pass          = "pass"
	Fail          = "fail"
	Indeterminate = "indeterminate"
)

type Endpoint struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	TCPURL     string `json:"tcpUrl,omitempty"`
	UDPAddress string `json:"udpAddress,omitempty"`
}

func ValidEndpoints(endpoints []Endpoint) bool {
	if len(endpoints) > 16 {
		return false
	}
	seen := make(map[string]bool)
	for _, e := range endpoints {
		if e.ID == "" || len(e.ID) > 64 || e.ID == "default" || seen[e.ID] || e.Name == "" || len(e.Name) > 128 || strings.ContainsFunc(e.Name, unicode.IsControl) ||
			strings.ContainsFunc(e.ID, func(c rune) bool {
				return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_')
			}) {
			return false
		}
		seen[e.ID] = true
		if e.TCPURL == "" && e.UDPAddress == "" {
			return false
		}
		if e.TCPURL != "" && !validTCP(e.TCPURL) {
			return false
		}
		if e.UDPAddress != "" {
			addr, err := netip.ParseAddrPort(e.UDPAddress)
			if err != nil || addr.Port() == 0 || addr.Addr().Zone() != "" || addr.Addr().IsUnspecified() || addr.Addr().IsMulticast() {
				return false
			}
		}
	}
	return true
}

// ValidTCPURL reports whether raw is an acceptable probe target: an HTTPS URL,
// or HTTP only when it points at a loopback IP. Userinfo, queries and fragments
// are rejected.
func ValidTCPURL(raw string) bool { return validTCP(raw) }

func validTCP(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return false
		}
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err == nil && (ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast()) {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && err == nil && ip.IsLoopback()
}

type Definition struct {
	DefinitionID string `json:"definitionId"`
	NodeID       string `json:"nodeId"`
	SourceID     string `json:"sourceId"`
	Fingerprint  string `json:"fingerprint"`
}

type Result struct {
	DefinitionID string `json:"definitionId"`
	Fingerprint  string `json:"fingerprint"`
	EndpointID   string `json:"endpointId"`
	TCPState     string `json:"tcpState"`
	UDPState     string `json:"udpState"`
	LatencyMs    int    `json:"latencyMs,omitempty"`
	ExitIP       string `json:"exitIp,omitempty"`
	Geo          string `json:"geo,omitempty"`
	CheckedAt    string `json:"checkedAt"`
	Reason       string `json:"reason,omitempty"`
}

type Summary struct {
	AllPass       int `json:"allPass"`
	PartialPass   int `json:"partialPass"`
	AllFail       int `json:"allFail"`
	NotTested     int `json:"notTested"`
	Indeterminate int `json:"indeterminate"`
}

// Summarize counts current definitions once, across all endpoint observations.
func Summarize(definitions []Definition, results []Result) Summary {
	type counts struct{ pass, fail, unknown int }
	index := make(map[[2]string]counts)
	for _, result := range results {
		key := [2]string{result.DefinitionID, result.Fingerprint}
		c := index[key]
		for _, s := range []string{result.TCPState, result.UDPState} {
			switch s {
			case Pass:
				c.pass++
			case Fail:
				c.fail++
			case Indeterminate:
				c.unknown++
			}
		}
		index[key] = c
	}
	var out Summary
	for _, d := range definitions {
		c := index[[2]string{d.DefinitionID, d.Fingerprint}]
		switch {
		case c.pass > 0 && c.fail+c.unknown == 0:
			out.AllPass++
		case c.pass > 0:
			out.PartialPass++
		case c.unknown > 0:
			out.Indeterminate++
		case c.fail > 0:
			out.AllFail++
		default:
			out.NotTested++
		}
	}
	return out
}
