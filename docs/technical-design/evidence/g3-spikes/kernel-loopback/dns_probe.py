"""Observe two native DNS policy paths over a loopback Shadowsocks outbound."""

import argparse
from contextlib import ExitStack
from pathlib import Path
import socket
import socketserver
import struct
import tempfile

from probe import HOST, address, free_port, listener, mihomo, read, running, sing_box, upstream


class Resolver(socketserver.BaseRequestHandler):
    ip = "192.0.2.11"

    def handle(self):
        query, sock = self.request
        if len(query) < 17:
            return
        offset = 12
        while query[offset]:
            offset += query[offset] + 1
        question = query[12:offset + 5]
        response = query[:2] + struct.pack("!5H", 0x8180, 1, 1, 0, 0) + question
        response += b"\xc0\x0c" + struct.pack("!HHIH", 1, 1, 0, 4) + socket.inet_aton(self.ip)
        sock.sendto(response, self.client_address)


class Alternate(Resolver):
    ip = "192.0.2.22"


def packet(name):
    header = struct.pack("!6H", 71, 0x0100, 1, 0, 0, 0)
    labels = b"".join(bytes((len(label),)) + label.encode("ascii") for label in name.split("."))
    return header + labels + b"\0" + struct.pack("!HH", 1, 1)


def query(port, name, via_socks):
    with ExitStack() as stack:
        sock = stack.enter_context(socket.socket(socket.AF_INET, socket.SOCK_DGRAM))
        sock.settimeout(2)
        prefix = b""
        if via_socks:
            control = stack.enter_context(socket.create_connection((HOST, port), timeout=2))
            control.sendall(b"\x05\x01\x00")
            assert read(control, 2) == b"\x05\x00"
            control.sendall(b"\x05\x03\x00" + address(0))
            assert read(control, 4) == b"\x05\x00\x00\x01"
            read(control, 4)
            port = struct.unpack("!H", read(control, 2))[0]
            prefix = b"\0\0\0" + address(53)
        sock.sendto(prefix + packet(name), (HOST, port))
        data, _ = sock.recvfrom(4096)
        if prefix:
            assert data.startswith(prefix)
            data = data[len(prefix):]
        assert data[:2] == b"\x00\x47" and data[2] & 0x80
        status = data[3] & 0x0F
        answers = struct.unpack("!H", data[6:8])[0]
        return socket.inet_ntoa(data[-4:]) if status == 0 and answers == 1 else None


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--mihomo", required=True, type=Path)
    parser.add_argument("--sing-box", required=True, type=Path)
    args = parser.parse_args()
    with ExitStack() as stack:
        root = Path(stack.enter_context(tempfile.TemporaryDirectory(prefix="rl-g3-dns-")))
        default = stack.enter_context(listener(socketserver.ThreadingUDPServer, Resolver))
        special = stack.enter_context(listener(socketserver.ThreadingUDPServer, Alternate))
        server, mh_port, sb_port, mh_dns_port = (free_port() for _ in range(4))
        mh = mihomo(mh_port, server, ())
        mh["dns"] = {
            "enable": True, "listen": f"{HOST}:{mh_dns_port}",
            "enhanced-mode": "redir-host", "use-hosts": False, "use-system-hosts": False,
            "nameserver": [f"udp://{HOST}:{default}#fixed"],
            "nameserver-policy": {"+.special.test": f"udp://{HOST}:{special}#fixed"},
        }
        sb = sing_box(sb_port, server, (default, special))
        sb["dns"] = {
            "servers": [
                {"type": "udp", "tag": "default", "server": HOST, "server_port": default, "detour": "fixture"},
                {"type": "udp", "tag": "special", "server": HOST, "server_port": special, "detour": "fixture"},
            ],
            "rules": [{"domain_suffix": ["special.test"], "server": "special"}],
            "final": "default",
        }
        sb["route"]["rules"] = [{"action": "sniff"}, {"protocol": "dns", "action": "hijack-dns"},
                                {"action": "reject"}]
        configurations = [("mihomo", args.mihomo, mh, mh_port, mh_dns_port, False),
                          ("sing-box", args.sing_box, sb, sb_port, sb_port, True)]
        with running(args.sing_box, "sing-box", upstream(server, (default, special)),
                     root / "dns-upstream", server):
            for kind, binary, config, inbound, dns, via_socks in configurations:
                with running(binary, kind, config, root / kind, inbound):
                    assert query(dns, "www.special.test", via_socks) == Alternate.ip
                    assert query(dns, "www.default.test", via_socks) == Resolver.ip
                    print(f"{kind}: DNS match and default returned their distinct answers over proxy", flush=True)
        for kind, binary, config, inbound, dns, via_socks in configurations:
            with running(binary, kind, config, root / f"{kind}-down", inbound):
                try:
                    result = query(dns, "uncached.special.test", via_socks)
                except (TimeoutError, ConnectionError):
                    result = None
                assert result is None, "DNS returned an answer with the selected proxy stopped"
                print(f"{kind}: no direct DNS fallback when selected proxy stopped", flush=True)


if __name__ == "__main__":
    main()
