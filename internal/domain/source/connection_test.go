package source

import "testing"

func TestConnectionEqualTreatsNilAndEmptyALPNAlike(t *testing.T) {
	withNil := Connection{
		Protocol: "vless", Server: "edge.example", Port: 443, Credential: "uuid-1",
		TLS: &TLS{ServerName: "sni.example"},
	}
	withEmpty := Connection{
		Protocol: "vless", Server: "edge.example", Port: 443, Credential: "uuid-1",
		TLS: &TLS{ServerName: "sni.example", ALPN: []string{}},
	}
	if !withNil.Equal(withEmpty) || !withEmpty.Equal(withNil) {
		t.Fatal("nil and empty ALPN must describe the same connection")
	}
	ordered := withEmpty
	ordered.TLS = &TLS{ServerName: "sni.example", ALPN: []string{"h2", "http/1.1"}}
	reordered := withEmpty
	reordered.TLS = &TLS{ServerName: "sni.example", ALPN: []string{"http/1.1", "h2"}}
	if ordered.Equal(reordered) {
		t.Fatal("ALPN is a preference order and must not compare equal when reordered")
	}
	withNil.Transport = Transport{Kind: "ws"}
	if withNil.Equal(withEmpty) {
		t.Fatal("a different transport must not compare equal")
	}
}

func TestConnectionEqualKeepsACloserLookAtFlagsAndSecrets(t *testing.T) {
	unspecified := Connection{Protocol: "hysteria2", Server: "edge.example", Port: 443}
	off := false
	explicitOff := unspecified
	explicitOff.UDP = &off
	if unspecified.Equal(explicitOff) {
		t.Fatal("an unspecified UDP flag must stay distinct from an explicit false")
	}
	left := Connection{Protocol: "trojan", Server: "edge.example", Port: 443, Credential: "secret-a"}
	right := Connection{Protocol: "trojan", Server: "edge.example", Port: 443, Credential: "secret-b"}
	if left.Equal(right) {
		t.Fatal("different credentials must not compare equal")
	}
	if !left.Equal(left.normalized()) {
		t.Fatal("normalizing a connection must not change its identity")
	}
	interval, otherInterval := 30, 45
	tuned := Connection{Protocol: "anytls", Server: "edge.example", Port: 443, IdleSessionTimeout: &interval}
	retuned := Connection{Protocol: "anytls", Server: "edge.example", Port: 443, IdleSessionTimeout: &interval}
	if !tuned.Equal(retuned) {
		t.Fatal("equal tuning values must compare equal")
	}
	retuned.IdleSessionTimeout = &otherInterval
	if tuned.Equal(retuned) {
		t.Fatal("different tuning values must not compare equal")
	}
}

// TestConnectionFingerprintStaysOnThePersistedEncoding pins the v1 fingerprint
// so existing workspace identities keep resolving; switching to the canonical
// encoding needs a new version prefix and a migration.
func TestConnectionFingerprintStaysOnThePersistedEncoding(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	connection := Connection{
		Protocol: "vless", Server: "edge.example", Port: 443, Credential: "uuid-1",
		Cipher: "auto", Flow: "xtls-rprx-vision",
		TLS:       &TLS{ServerName: "sni.example", ALPN: []string{}},
		Transport: Transport{Kind: "ws", Path: "/ws", Host: "host.example"},
	}
	got, err := ConnectionFingerprint(key, connection)
	if err != nil {
		t.Fatal(err)
	}
	const want = "190b67b4601072b15a7ccc7b661f644624bc69e8d5b89ea9703557968ad4edc2"
	if got != want {
		t.Fatalf("fingerprint drifted: got %s, want %s", got, want)
	}
}
