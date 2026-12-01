package probe

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"relayloom/internal/adapters/targetsingbox"
	detectionapp "relayloom/internal/application/detection"
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/detection"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
	"relayloom/internal/infrastructure/kernel"
)

const connectTimeout = 10 * time.Second

type Runner struct {
	Validator *kernel.Validator
	// Timeout optionally widens the kernel staging window for a long batch.
	// Zero keeps the validator's default (30s).
	Timeout time.Duration
}

func (r Runner) Probe(ctx context.Context, connection source.Connection, endpoint detection.Endpoint) detection.Result {
	return r.ProbeBatch(ctx, []detectionapp.ProbeTarget{{Connection: connection, Endpoint: endpoint}}, nil)[0]
}

// ProbeBatch stages and verifies the kernel once, then runs each probe in its
// own isolated kernel process. Results are returned in input order; entries
// abandoned because the context ended carry the not-tested default.
func (r Runner) ProbeBatch(ctx context.Context, targets []detectionapp.ProbeTarget, each func(int, detection.Result)) []detection.Result {
	results := make([]detection.Result, len(targets))
	for i := range results {
		results[i] = detection.Result{TCPState: detection.NotTested, UDPState: detection.NotTested}
	}
	issue := func(index int, code string) {
		endpoint := targets[index].Endpoint
		results[index].Reason = code
		if endpoint.TCPURL != "" || endpoint.UDPAddress == "" {
			results[index].TCPState = detection.Indeterminate
		}
		if endpoint.UDPAddress != "" {
			results[index].UDPState = detection.Indeterminate
		}
	}
	if len(targets) == 0 {
		return results
	}
	if r.Validator == nil {
		for i := range targets {
			issue(i, "KERNEL_NOT_CONFIGURED")
			if each != nil {
				each(i, results[i])
			}
		}
		return results
	}
	run := func(ctx context.Context, home, executable string) error {
		for i, target := range targets {
			if ctx.Err() != nil {
				break
			}
			if target.Endpoint.TCPURL == "" && target.Endpoint.UDPAddress == "" {
				issue(i, "PROBE_ENDPOINT_NOT_CONFIGURED")
				if each != nil {
					each(i, results[i])
				}
				continue
			}
			if !targetsingbox.Compatible(target.Connection) {
				issue(i, "PROBE_CONNECTION_INCOMPATIBLE")
				if each != nil {
					each(i, results[i])
				}
				continue
			}
			if err := runKernelProbe(ctx, home, executable, target.Connection, target.Endpoint, &results[i]); err != nil {
				issue(i, "PROBE_START_FAILED")
			}
			if each != nil {
				each(i, results[i])
			}
		}
		return nil
	}
	var diagnostics []generation.Diagnostic
	if r.Timeout > 0 {
		diagnostics = r.Validator.WithApprovedBinaryTimeout(ctx, r.Timeout, run)
	} else {
		diagnostics = r.Validator.WithApprovedBinary(ctx, run)
	}
	if len(diagnostics) > 0 {
		for i := range targets {
			if results[i].Reason == "" {
				issue(i, diagnostics[0].Code)
				if each != nil {
					each(i, results[i])
				}
			}
		}
	}
	return results
}

func runKernelProbe(ctx context.Context, home, executable string, connection source.Connection, endpoint detection.Endpoint, out *detection.Result) error {
	// The checking kernel takes a port, not a pre-bound socket. Reserve a fresh
	// ephemeral address and authenticate the listener with a one-shot secret.
	listen, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	port := listen.Addr().(*net.TCPAddr).Port
	if err := listen.Close(); err != nil {
		return err
	}
	var secret [24]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return err
	}
	defer clear(secret[:])
	client := socksClient{address: net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), user: "relayloom", password: base64.RawURLEncoding.EncodeToString(secret[:])}
	config, err := probeConfig(connection, port, client)
	if err != nil {
		return err
	}
	defer clear(config)
	path := filepath.Join(home, "probe.json")
	if err := os.WriteFile(path, config, 0600); err != nil {
		return err
	}
	// A batch reuses the private staging directory; never leave one probe's
	// connection parameters behind for the next probe.
	defer os.Remove(path)
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	job, err := kernel.StartIsolated(kernel.Command(run, home, executable, "run", "-c", path), 1)
	if err != nil {
		return err
	}
	done := make(chan struct{})
	go func() { _ = job.Wait(); close(done) }()
	defer func() { cancel(); <-done; _ = job.Close() }()
	wait, cancelWait := context.WithTimeout(ctx, connectTimeout)
	defer cancelWait()
	if err := waitForListener(wait, client.address, done); err != nil {
		return err
	}
	runEndpoint(ctx, client, endpoint, out)
	return nil
}

func probeConfig(conn source.Connection, port int, client socksClient) ([]byte, error) {
	node := resources.Ref{Kind: "node", ID: "probe"}
	payload, issues, err := targetsingbox.Compile(generation.FullSnapshot{
		Snapshot: generation.Snapshot{Target: resources.Target{ID: "probe", Format: "singbox"},
			Nodes: []generation.Selection{{NodeID: node.ID, Definition: generation.Definition{Connection: conn}}}},
		Routes: []generation.Route{{ID: "final", Final: true, Outbound: node}},
	})
	if err != nil || len(issues) > 0 {
		return nil, errors.New("probe config is incompatible")
	}
	defer clear(payload)
	var config map[string]any
	if err := json.Unmarshal(payload, &config); err != nil {
		return nil, err
	}
	config["inbounds"] = []map[string]any{{"type": "mixed", "tag": "local", "listen": "127.0.0.1", "listen_port": port,
		"users": []map[string]string{{"username": client.user, "password": client.password}}}}
	config["log"] = map[string]bool{"disabled": true}
	return json.Marshal(config)
}

func waitForListener(ctx context.Context, address string, done <-chan struct{}) error {
	ticks := time.NewTicker(50 * time.Millisecond)
	defer ticks.Stop()
	for {
		conn, err := (&net.Dialer{Timeout: 100 * time.Millisecond}).DialContext(ctx, "tcp4", address)
		if err == nil {
			conn.Close()
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
			return errors.New("kernel exited")
		case <-ticks.C:
		}
	}
}

func runEndpoint(ctx context.Context, client socksClient, e detection.Endpoint, out *detection.Result) {
	if e.TCPURL != "" {
		run, cancel := context.WithTimeout(ctx, connectTimeout)
		checkTCP(run, client, e.TCPURL, out)
		cancel()
	}
	if e.UDPAddress != "" {
		run, cancel := context.WithTimeout(ctx, connectTimeout)
		checkUDP(run, client, e.UDPAddress, out)
		cancel()
	}
}

func checkTCP(ctx context.Context, client socksClient, address string, out *detection.Result) {
	out.TCPState = detection.Indeterminate
	transport := &http.Transport{DialContext: func(ctx context.Context, _, target string) (net.Conn, error) {
		conn, _, err := client.request(ctx, 1, target)
		return conn, err
	}}
	defer transport.CloseIdleConnections()
	httpClient := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		out.Reason = "PROBE_ENDPOINT_INVALID"
		return
	}
	started := time.Now()
	response, err := httpClient.Do(request)
	if err != nil {
		out.Reason = "TCP_PROBE_INDETERMINATE"
		return
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		out.TCPState, out.Reason = detection.Fail, "TCP_PROBE_REJECTED"
		return
	}
	out.TCPState, out.LatencyMs = detection.Pass, int(time.Since(started).Milliseconds())
	body, err := io.ReadAll(io.LimitReader(response.Body, 4097))
	if err != nil || len(body) > 4096 {
		return
	}
	var info struct{ IP, Geo string }
	if json.Unmarshal(body, &info) == nil {
		if ip, err := netip.ParseAddr(info.IP); err == nil && ip.Zone() == "" {
			out.ExitIP = ip.String()
		}
		if len(info.Geo) == 2 && info.Geo[0] >= 'A' && info.Geo[0] <= 'Z' && info.Geo[1] >= 'A' && info.Geo[1] <= 'Z' {
			out.Geo = info.Geo
		}
	}
}

func checkUDP(ctx context.Context, client socksClient, endpoint string, out *detection.Result) {
	out.UDPState = detection.Indeterminate
	if err := echoUDP(ctx, client, endpoint); err != nil {
		if out.Reason == "" {
			out.Reason = "UDP_PROBE_INDETERMINATE"
		}
		return
	}
	out.UDPState = detection.Pass
}

func echoUDP(ctx context.Context, client socksClient, endpoint string) error {
	control, relay, err := client.request(ctx, 3, "0.0.0.0:0")
	if err != nil {
		return err
	}
	defer control.Close()
	if relay.Addr().IsUnspecified() {
		relay = netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), relay.Port())
	}
	if !relay.Addr().IsLoopback() || relay.Port() == 0 {
		return errors.New("invalid local relay")
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "udp", relay.String())
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	addr, err := socksAddress(endpoint)
	if err != nil {
		return err
	}
	var nonce [24]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	packet := append(append([]byte{0, 0, 0}, addr...), nonce[:]...)
	if _, err := conn.Write(packet); err != nil {
		return err
	}
	var response [512]byte
	length, err := conn.Read(response[:])
	if err != nil {
		return err
	}
	if length < 4 || !bytes.Equal(response[:3], []byte{0, 0, 0}) {
		return errors.New("invalid SOCKS UDP header")
	}
	reader := bytes.NewReader(response[3:length])
	peer, err := readSocksAddress(reader)
	want, _ := netip.ParseAddrPort(endpoint)
	want = netip.AddrPortFrom(want.Addr().Unmap(), want.Port())
	received, _ := io.ReadAll(reader)
	if err != nil || peer != want || !bytes.Equal(received, nonce[:]) {
		return errors.New("UDP echo mismatch")
	}
	return nil
}
