package probe

import (
	"encoding/json"
	"errors"

	"go.yaml.in/yaml/v3"

	"relayloom/internal/adapters/target/mihomo"
	"relayloom/internal/adapters/target/singbox"
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/protocol"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

const UnsupportedProtocolCode = "PROBE_KERNEL_UNSUPPORTED_PROTOCOL"

// Adapter defines how a specific proxy kernel validates support for a
// connection and builds its minimal single-node loopback probe configuration.
type Adapter interface {
	ID() string
	Supports(conn source.Connection) (bool, string)
	BuildProbeConfig(conn source.Connection, socksPort int, user, password string) (filename string, data []byte, args []string, err error)
}

// AdapterForID returns the probe adapter for the given kernel ID.
// Unknown or empty IDs default to singbox.
func AdapterForID(id string) Adapter {
	switch id {
	case "mihomo":
		return mihomoAdapter{}
	case "xray":
		return xrayAdapter{}
	default:
		return singboxAdapter{}
	}
}

// SupportedProtocols returns the list of protocol IDs supported by the adapter.
func SupportedProtocols(id string) []string {
	switch id {
	case "xray":
		return []string{"ss", "vless", "trojan"}
	default:
		return []string{"ss", "vless", "trojan", "hysteria2", "anytls"}
	}
}

type singboxAdapter struct{}

func (singboxAdapter) ID() string { return "singbox" }

func (singboxAdapter) Supports(conn source.Connection) (bool, string) {
	if !singbox.Compatible(conn) {
		return false, "PROBE_CONNECTION_INCOMPATIBLE"
	}
	return true, ""
}

func (singboxAdapter) BuildProbeConfig(conn source.Connection, socksPort int, user, password string) (string, []byte, []string, error) {
	node := resources.Ref{Kind: "node", ID: "probe"}
	config, issues, err := singbox.BuildConfigMap(generation.FullSnapshot{
		Snapshot: generation.Snapshot{
			Target: resources.Target{ID: "probe", Format: "singbox"},
			Nodes:  []generation.Selection{{NodeID: node.ID, Definition: generation.Definition{Connection: conn}}},
		},
		Routes: []generation.Route{{ID: "final", Final: true, Outbound: node}},
	})
	if err != nil || len(issues) > 0 {
		return "", nil, nil, errors.New("probe config is incompatible")
	}
	config["inbounds"] = []map[string]any{{
		"type":        "mixed",
		"tag":         "local",
		"listen":      "127.0.0.1",
		"listen_port": socksPort,
		"users":       []map[string]string{{"username": user, "password": password}},
	}}
	config["log"] = map[string]bool{"disabled": true}
	out, err := json.Marshal(config)
	if err != nil {
		return "", nil, nil, err
	}
	return "probe.json", out, []string{"run", "-c"}, nil
}

type mihomoAdapter struct{}

func (mihomoAdapter) ID() string { return "mihomo" }

func (mihomoAdapter) Supports(conn source.Connection) (bool, string) {
	if !mihomo.Compatible(conn) {
		return false, "PROBE_CONNECTION_INCOMPATIBLE"
	}
	return true, ""
}

func (mihomoAdapter) BuildProbeConfig(conn source.Connection, socksPort int, user, password string) (string, []byte, []string, error) {
	node := resources.Ref{Kind: "node", ID: "probe"}
	config, issues, err := mihomo.BuildConfigMap(generation.FullSnapshot{
		Snapshot: generation.Snapshot{
			Target: resources.Target{ID: "probe", Format: "mihomo"},
			Nodes:  []generation.Selection{{NodeID: node.ID, Definition: generation.Definition{Connection: conn}}},
		},
		Routes: []generation.Route{{ID: "final", Final: true, Outbound: node}},
	})
	if err != nil || len(issues) > 0 {
		return "", nil, nil, errors.New("probe config is incompatible")
	}
	// A probe runs one throwaway instance beside the live one, so every
	// listener key and client sniffer the target compiler emits has to go: a
	// second process must never contend for the ports the real configuration
	// owns, an external controller would expose an unauthenticated API while
	// the probe runs, and loopback probes do not need domain sniffing. The
	// probe gets its own socks port and no other inbound.
	for _, key := range []string{"port", "mixed-port", "redir-port", "tproxy-port", "external-controller", "external-ui", "sniffer"} {
		delete(config, key)
	}
	config["socks-port"] = socksPort
	config["bind-address"] = "127.0.0.1"
	config["allow-lan"] = false
	config["log-level"] = "silent"
	config["authentication"] = []string{user + ":" + password}
	config["skip-auth-prefixes"] = []string{}
	out, err := yaml.Marshal(config)
	if err != nil {
		return "", nil, nil, err
	}
	return "probe.yaml", out, []string{"-d", ".", "-f"}, nil
}

type xrayAdapter struct{}

func (xrayAdapter) ID() string { return "xray" }

func (xrayAdapter) Supports(conn source.Connection) (bool, string) {
	switch conn.Protocol {
	case "ss", "trojan", "vless":
	default:
		return false, UnsupportedProtocolCode
	}
	if !protocol.ValidConnection(conn) {
		return false, "PROBE_CONNECTION_INCOMPATIBLE"
	}
	return true, ""
}

func (xrayAdapter) BuildProbeConfig(conn source.Connection, socksPort int, user, password string) (string, []byte, []string, error) {
	if ok, reason := (xrayAdapter{}).Supports(conn); !ok {
		return "", nil, nil, errors.New(reason)
	}
	outbound, err := xrayOutbound(conn)
	if err != nil {
		return "", nil, nil, err
	}
	config := map[string]any{
		"log": map[string]string{"loglevel": "none"},
		"inbounds": []map[string]any{{
			"tag":      "local",
			"listen":   "127.0.0.1",
			"port":     socksPort,
			"protocol": "socks",
			"settings": map[string]any{
				"auth":     "password",
				"accounts": []map[string]string{{"user": user, "pass": password}},
				"udp":      true,
				"ip":       "127.0.0.1",
			},
		}},
		"outbounds": []map[string]any{outbound},
	}
	out, err := json.Marshal(config)
	if err != nil {
		return "", nil, nil, err
	}
	return "probe.json", out, []string{"run", "-c"}, nil
}

func xrayOutbound(conn source.Connection) (map[string]any, error) {
	switch conn.Protocol {
	case "ss":
		return map[string]any{
			"tag":      "proxy",
			"protocol": "shadowsocks",
			"settings": map[string]any{
				"servers": []map[string]any{{
					"address":  conn.Server,
					"port":     conn.Port,
					"method":   conn.Cipher,
					"password": conn.Credential,
				}},
			},
		}, nil
	case "trojan":
		return map[string]any{
			"tag":      "proxy",
			"protocol": "trojan",
			"settings": map[string]any{
				"servers": []map[string]any{{
					"address":  conn.Server,
					"port":     conn.Port,
					"password": conn.Credential,
				}},
			},
			"streamSettings": xrayStreamSettings(conn),
		}, nil
	case "vless":
		user := map[string]any{
			"id":         conn.Credential,
			"encryption": "none",
		}
		if conn.Flow != "" {
			user["flow"] = conn.Flow
		}
		return map[string]any{
			"tag":      "proxy",
			"protocol": "vless",
			"settings": map[string]any{
				"vnext": []map[string]any{{
					"address": conn.Server,
					"port":    conn.Port,
					"users":   []map[string]any{user},
				}},
			},
			"streamSettings": xrayStreamSettings(conn),
		}, nil
	default:
		return nil, errors.New(UnsupportedProtocolCode)
	}
}

func xrayStreamSettings(conn source.Connection) map[string]any {
	stream := map[string]any{"network": "tcp"}
	switch conn.Transport.Kind {
	case "ws":
		stream["network"] = "ws"
		ws := map[string]any{"path": conn.Transport.Path}
		if conn.Transport.Host != "" {
			ws["headers"] = map[string]string{"Host": conn.Transport.Host}
		}
		stream["wsSettings"] = ws
	case "grpc":
		stream["network"] = "grpc"
		stream["grpcSettings"] = map[string]string{"serviceName": conn.Transport.ServiceName}
	}
	if conn.TLS == nil {
		return stream
	}
	fp := protocol.TLSFingerprint(*conn.TLS)
	if r := conn.TLS.Reality; r != nil {
		stream["security"] = "reality"
		reality := map[string]any{
			"serverName": conn.TLS.ServerName,
			"publicKey":  protocol.RealityKey(r.PublicKey),
			"shortId":    r.ShortID,
		}
		if fp != "" {
			reality["fingerprint"] = fp
		}
		stream["realitySettings"] = reality
		return stream
	}
	stream["security"] = "tls"
	tls := map[string]any{}
	if conn.TLS.ServerName != "" {
		tls["serverName"] = conn.TLS.ServerName
	}
	if conn.TLS.Insecure {
		tls["allowInsecure"] = true
	}
	if len(conn.TLS.ALPN) > 0 {
		tls["alpn"] = conn.TLS.ALPN
	}
	if fp != "" {
		tls["fingerprint"] = fp
	}
	stream["tlsSettings"] = tls
	return stream
}
