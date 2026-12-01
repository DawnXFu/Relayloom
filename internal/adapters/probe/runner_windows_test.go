package probe

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"
	"time"

	detectionapp "relayloom/internal/application/detection"
	"relayloom/internal/domain/detection"
	"relayloom/internal/infrastructure/kernel"
)

func TestProbeRequiresApprovedKernel(t *testing.T) {
	runner := Runner{Validator: kernel.NewValidator(kernel.KernelConfig{})}
	targets := []detectionapp.ProbeTarget{{Endpoint: detection.Endpoint{
		ID: "local", TCPURL: "http://127.0.0.1:1", UDPAddress: "127.0.0.1:2",
	}}}
	var out detection.Result
	runner.ProbeBatch(t.Context(), targets, func(_ int, result detection.Result) { out = result })
	if out.Reason != "KERNEL_NOT_CONFIGURED" || out.TCPState != detection.Indeterminate || out.UDPState != detection.Indeterminate {
		t.Fatalf("unexpected result %v", out)
	}
}

func TestProbeUsesLoopbackSOCKSForTCPAndUDPEcho(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tcp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"ip":"192.0.2.1","geo":"CN"}`)
	}))
	defer tcp.Close()
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	go func() {
		buf := make([]byte, 128)
		n, peer, err := udp.ReadFromUDP(buf)
		if err == nil {
			_, _ = udp.WriteToUDP(buf[:n], peer)
		}
	}()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	var relay sync.WaitGroup
	go func() {
		for range 2 {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			relay.Go(func() { defer conn.Close(); fixtureSOCKS(ctx, conn, udp.LocalAddr().String()) })
		}
	}()
	out := detection.Result{}
	runEndpoint(ctx, socksClient{address: listener.Addr().String(), user: "test", password: "fixture"}, detection.Endpoint{
		ID: "test", TCPURL: tcp.URL, UDPAddress: udp.LocalAddr().String(),
	}, &out)
	relay.Wait()
	if out.Reason != "" || out.TCPState != detection.Pass || out.UDPState != detection.Pass || out.ExitIP != "192.0.2.1" || out.Geo != "CN" {
		t.Fatalf("loopback probes failed: %+v", out)
	}
}

func fixtureSOCKS(ctx context.Context, conn net.Conn, udpTarget string) {
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	read := func(n int) []byte {
		b := make([]byte, n)
		if _, err := io.ReadFull(conn, b); err != nil {
			return nil
		}
		return b
	}
	if !bytes.Equal(read(3), []byte{5, 1, 2}) {
		return
	}
	if _, err := conn.Write([]byte{5, 2}); err != nil {
		return
	}
	if !bytes.Equal(read(2), []byte{1, 4}) || !bytes.Equal(read(4), []byte("test")) || !bytes.Equal(read(1), []byte{7}) || !bytes.Equal(read(7), []byte("fixture")) {
		return
	}
	if _, err := conn.Write([]byte{1, 0}); err != nil {
		return
	}
	request := read(3)
	if len(request) != 3 {
		return
	}
	dest, err := readSocksAddress(conn)
	if err != nil {
		return
	}
	if request[1] == 1 && dest.Addr().IsLoopback() {
		peer, err := (&net.Dialer{}).DialContext(ctx, "tcp4", dest.String())
		if err != nil {
			return
		}
		defer peer.Close()
		_ = peer.SetDeadline(deadline)
		if _, err := conn.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0}); err != nil {
			return
		}
		copyDone := make(chan struct{})
		go func() { _, _ = io.Copy(peer, conn); _ = peer.(*net.TCPConn).CloseWrite(); close(copyDone) }()
		_, _ = io.Copy(conn, peer)
		_ = conn.Close()
		<-copyDone
		return
	}
	if request[1] != 3 {
		return
	}
	listen, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return
	}
	defer listen.Close()
	_ = listen.SetDeadline(deadline)
	listenerAddr, _ := socksAddress(listen.LocalAddr().String())
	if _, err := conn.Write(append([]byte{5, 0, 0}, listenerAddr...)); err != nil {
		return
	}
	buf := make([]byte, 512)
	n, remote, err := listen.ReadFromUDP(buf)
	if err != nil || n < 10 {
		return
	}
	packet := bytes.NewReader(buf[3:n])
	target, err := readSocksAddress(packet)
	if err != nil || target != netip.MustParseAddrPort(udpTarget) {
		return
	}
	data, _ := io.ReadAll(packet)
	upstream, err := (&net.Dialer{}).DialContext(ctx, "udp4", target.String())
	if err != nil {
		return
	}
	defer upstream.Close()
	_ = upstream.SetDeadline(deadline)
	if _, err := upstream.Write(data); err != nil {
		return
	}
	length, err := upstream.Read(buf)
	if err != nil {
		return
	}
	address, _ := socksAddress(target.String())
	_, _ = listen.WriteToUDP(append(append([]byte{0, 0, 0}, address...), buf[:length]...), remote)
}
