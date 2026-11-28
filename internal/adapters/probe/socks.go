package probe

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
)

type socksClient struct{ address, user, password string }

func (s socksClient) request(ctx context.Context, command byte, destination string) (_ net.Conn, _ netip.AddrPort, err error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp4", s.address)
	if err != nil {
		return nil, netip.AddrPort{}, err
	}
	defer func() {
		if err != nil {
			conn.Close()
		}
	}()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if _, err = conn.Write([]byte{5, 1, 2}); err != nil {
		return nil, netip.AddrPort{}, err
	}
	reply := make([]byte, 2)
	if _, err = io.ReadFull(conn, reply); err != nil || !bytes.Equal(reply, []byte{5, 2}) {
		return nil, netip.AddrPort{}, errors.New("SOCKS authentication required")
	}
	auth := append([]byte{1, byte(len(s.user))}, s.user...)
	auth = append(append(auth, byte(len(s.password))), s.password...)
	defer clear(auth)
	if _, err = conn.Write(auth); err != nil {
		return nil, netip.AddrPort{}, err
	}
	if _, err = io.ReadFull(conn, reply); err != nil || !bytes.Equal(reply, []byte{1, 0}) {
		return nil, netip.AddrPort{}, errors.New("SOCKS authentication failed")
	}
	addr, err := socksAddress(destination)
	if err != nil {
		return nil, netip.AddrPort{}, err
	}
	if _, err = conn.Write(append([]byte{5, command, 0}, addr...)); err != nil {
		return nil, netip.AddrPort{}, err
	}
	header := make([]byte, 3)
	if _, err = io.ReadFull(conn, header); err != nil {
		return nil, netip.AddrPort{}, err
	}
	if header[0] != 5 || header[1] != 0 || header[2] != 0 {
		return nil, netip.AddrPort{}, errors.New("SOCKS request refused")
	}
	peer, err := readSocksAddress(conn)
	if err != nil {
		return nil, netip.AddrPort{}, err
	}
	return conn, peer, nil
}

func socksAddress(address string) ([]byte, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return nil, err
	}
	var record []byte
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		atyp := byte(1)
		if ip.Is6() {
			atyp = 4
		}
		record = append([]byte{atyp}, ip.AsSlice()...)
	} else if host != "" && len(host) <= 255 {
		record = append([]byte{3, byte(len(host))}, host...)
	} else {
		return nil, errors.New("invalid SOCKS destination")
	}
	return binary.BigEndian.AppendUint16(record, uint16(n)), nil
}

func readSocksAddress(reader io.Reader) (netip.AddrPort, error) {
	var one [1]byte
	if _, err := io.ReadFull(reader, one[:]); err != nil {
		return netip.AddrPort{}, err
	}
	kind := one[0]
	var n int
	switch kind {
	case 1:
		n = 4
	case 4:
		n = 16
	case 3:
		if _, err := io.ReadFull(reader, one[:]); err != nil {
			return netip.AddrPort{}, err
		}
		n = int(one[0])
	default:
		return netip.AddrPort{}, fmt.Errorf("invalid SOCKS address type")
	}
	address := make([]byte, n+2)
	if _, err := io.ReadFull(reader, address); err != nil {
		return netip.AddrPort{}, err
	}
	ip, _ := netip.AddrFromSlice(address[:n])
	// Address domain is acceptable in a TCP bind reply, but never used as a relay.
	if kind == 3 {
		ip = netip.Addr{}
	}
	return netip.AddrPortFrom(ip.Unmap(), binary.BigEndian.Uint16(address[n:])), nil
}
