"""Real TCP/UDP through two proxy cores using synthetic loopback sockets."""

import argparse
import base64
from contextlib import contextmanager, ExitStack
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
import socket
import socketserver
import struct
import subprocess
import tempfile
import threading
import time
from urllib.parse import urlsplit

HOST = "127.0.0.1"
METHOD = "aes-128-gcm"
SECRET = "rl-g3-synthetic-fixture"
DATA = b"g3-local-echo"


def read(sock, size):
    result = b""
    while len(result) < size:
        data = sock.recv(size - len(result))
        if not data:
            raise EOFError("peer closed")
        result += data
    return result


def address(port):
    return b"\x01" + socket.inet_aton(HOST) + struct.pack("!H", port)


def probe(proxy, port, udp=False):
    with socket.create_connection((HOST, proxy), timeout=2) as client:
        client.sendall(b"\x05\x01\x00")
        assert read(client, 2) == b"\x05\x00"
        command = 3 if udp else 1
        client.sendall(bytes((5, command, 0)) + address(0 if udp else port))
        version, status, reserved, family = read(client, 4)
        assert version == 5 and reserved == 0
        if status:
            raise ConnectionError(f"SOCKS status {status}")
        assert family in (1, 4)
        read(client, 4 if family == 1 else 16)
        bound_port = struct.unpack("!H", read(client, 2))[0]
        if not udp:
            client.sendall(DATA)
            assert read(client, len(DATA)) == DATA
            return
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as relay:
            relay.settimeout(2)
            packet = b"\0\0\0" + address(port) + DATA
            relay.sendto(packet, (HOST, bound_port))
            response, source = relay.recvfrom(4096)
            assert response == packet and source == (HOST, bound_port)


class TCP(socketserver.BaseRequestHandler):
    def handle(self):
        self.request.settimeout(2)
        self.request.sendall(read(self.request, len(DATA)))


class UDP(socketserver.BaseRequestHandler):
    def handle(self):
        data, sock = self.request
        sock.sendto(data, self.client_address)


@contextmanager
def listener(server_type, handler):
    with server_type((HOST, 0), handler) as server:
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            yield server.server_address[1]
        finally:
            server.shutdown()
            thread.join()


def free_port():
    with socket.socket() as sock:
        sock.bind((HOST, 0))
        return sock.getsockname()[1]


@contextmanager
def running(binary, kind, config, directory, port):
    directory.mkdir(exist_ok=True)
    path = directory / "config.json"
    path.write_text(json.dumps(config, indent=2), encoding="utf-8")
    args = ["run", "-c", str(path)] if kind == "sing-box" else ["-d", str(directory), "-f", str(path)]
    log_path = directory / "process.log"
    with log_path.open("wb") as log:
        process = subprocess.Popen([str(binary), *args], cwd=directory, stdout=log, stderr=log)
        try:
            deadline = time.monotonic() + 7
            while time.monotonic() < deadline and process.poll() is None:
                with socket.socket() as sock:
                    sock.settimeout(0.2)
                    if sock.connect_ex((HOST, port)) == 0:
                        break
                time.sleep(0.05)
            else:
                text = log_path.read_text(encoding="utf-8", errors="replace").replace(SECRET, "<synthetic>")
                raise AssertionError(f"{directory.name} failed to listen: {text}")
            yield
        except Exception:
            log.flush()
            text = log_path.read_text(encoding="utf-8", errors="replace").replace(SECRET, "<synthetic>")
            print(f"{directory.name} log:\n{text[-3500:]}", flush=True)
            raise
        finally:
            if process.poll() is None:
                process.kill()
            process.wait(timeout=5)
    assert SECRET.encode() not in log_path.read_bytes()
    with socket.socket() as sock:
        assert sock.connect_ex((HOST, port)) != 0
    print(f"{directory.name}: process reaped, port closed, synthetic credential absent from log", flush=True)


def upstream(port, allow):
    return {
        "inbounds": [{"type": "shadowsocks", "listen": HOST, "listen_port": port,
                      "method": METHOD, "password": SECRET}],
        "outbounds": [{"type": "direct", "tag": "echo"}],
        "route": {"rules": [{"ip_cidr": ["127.0.0.1/32"], "port": list(allow), "outbound": "echo"},
                            {"action": "reject"}]},
    }


def sing_box(port, server, allow):
    return {
        "inbounds": [{"type": "socks", "listen": HOST, "listen_port": port}],
        "outbounds": [{"type": "shadowsocks", "tag": "fixture", "server": HOST, "server_port": server,
                       "method": METHOD, "password": SECRET}],
        "route": {"rules": [{"ip_cidr": ["127.0.0.1/32"], "port": list(allow), "outbound": "fixture"},
                            {"action": "reject"}]},
    }


def mihomo(port, server, allow):
    return {
        "socks-port": port, "bind-address": HOST, "allow-lan": False, "mode": "rule",
        "tun": {"enable": False}, "dns": {"enable": False}, "geox-url": {},
        "proxies": [{"name": "fixture", "type": "ss", "server": HOST, "port": server,
                     "cipher": METHOD, "password": SECRET, "udp": True}],
        "proxy-groups": [{"name": "fixed", "type": "select", "proxies": ["fixture"]}],
        "rules": [*[f"AND,((IP-CIDR,127.0.0.1/32,no-resolve),(DST-PORT,{p})),fixed" for p in allow],
                  "MATCH,REJECT"],
    }


def expect_rejected(*args):
    try:
        probe(*args)
    except (ConnectionError, TimeoutError, EOFError):
        return
    raise AssertionError("rejected destination echoed data")


def synthetic_connection(server):
    user = base64.urlsafe_b64encode(f"{METHOD}:{SECRET}".encode()).decode().rstrip("=")
    line = f"ss://{user}@{HOST}:{server}#fixture"
    subscription = base64.b64encode((line + "\n").encode())
    recovered = base64.b64decode(subscription, validate=True).decode().strip()
    parts = urlsplit(recovered)
    assert parts.scheme == "ss" and parts.hostname == HOST and parts.port == server
    assert parts.fragment == "fixture" and not parts.query and not parts.path
    user = parts.username
    method, secret = base64.urlsafe_b64decode(user + "=" * (-len(user) % 4)).decode().split(":", 1)
    assert method == METHOD and secret == SECRET
    print("synthetic SIP002: URI/Base64 roundtrip; decoded fields feed both core configurations", flush=True)
    return parts.hostname, parts.port, method, secret


def configure(kind, port, connection, allow):
    host, server, method, secret = connection
    if kind == "mihomo":
        config = mihomo(port, server, allow)
        config["proxies"][0].update(server=host, cipher=method, password=secret)
    else:
        config = sing_box(port, server, allow)
        config["outbounds"][0].update(server=host, method=method, password=secret)
    return config


def remote_rules(args, stack, root, tcp, other):
    class Provider(BaseHTTPRequestHandler):
        active = tcp
        failed = threading.Event()

        def do_GET(self):
            if self.active is None:
                self.send_error(503)
                self.failed.set()
                return
            if self.path == "/mihomo":
                body = f"payload:\n  - 'DST-PORT,{self.active}'\n".encode()
            else:
                body = json.dumps({"version": 3, "rules": [{"port": [self.active]}]}).encode()
            self.send_response(200)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, *_):
            pass

    provider_port = stack.enter_context(listener(ThreadingHTTPServer, Provider))
    server = free_port()
    with running(args.sing_box, "sing-box", upstream(server, (tcp, other)), root / "rules-upstream", server):
        for kind, binary, make_config in (("mihomo", args.mihomo, mihomo),
                                            ("sing-box", args.sing_box, sing_box)):
            local = free_port()
            config = make_config(local, server, (tcp, other))
            url = f"http://{HOST}:{provider_port}/{kind}"
            Provider.active = tcp
            Provider.failed.clear()
            if kind == "mihomo":
                config["rule-providers"] = {"remote": {"type": "http", "behavior": "classical",
                                                        "url": url, "proxy": "DIRECT",
                                                        "path": "./fixture.yaml", "interval": 1}}
                config["rules"] = ["RULE-SET,remote,fixed", "MATCH,REJECT"]
            else:
                config["experimental"] = {"cache_file": {"enabled": True, "path": "fixture.db"}}
                config["outbounds"].append({"type": "direct", "tag": "fixture-provider"})
                config["route"]["rule_set"] = [{"type": "remote", "tag": "remote", "format": "source",
                                                  "url": url, "download_detour": "fixture-provider",
                                                  "update_interval": "1s"}]
                config["route"]["rules"] = [{"rule_set": ["remote"], "outbound": "fixture"},
                                              {"action": "reject"}]
            directory = root / f"{kind}-rules"
            with running(binary, kind, config, directory, local):
                def await_match(port):
                    deadline = time.monotonic() + 8
                    while time.monotonic() < deadline:
                        try:
                            probe(local, port)
                            return
                        except (ConnectionError, TimeoutError, EOFError):
                            time.sleep(0.25)
                    raise AssertionError(f"{kind} remote provider did not apply update")

                await_match(tcp)
                expect_rejected(local, other)
                Provider.active = other
                await_match(other)
                expect_rejected(local, tcp)
                print(f"{kind}: native remote rule download and refresh changed actual TCP route", flush=True)
                Provider.active = None
                assert Provider.failed.wait(5), "client did not try to refresh unavailable provider"
                probe(local, other)
                expect_rejected(local, tcp)
                print(f"{kind}: HTTP 503 refresh retained last effective rules", flush=True)
            with running(binary, kind, config, directory, local):
                await_match(other)
                expect_rejected(local, tcp)
                print(f"{kind}: last effective rules restored on restart while provider returned 503", flush=True)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--mihomo", type=Path, required=True)
    parser.add_argument("--sing-box", type=Path, required=True)
    parser.add_argument("--remote-rules", action="store_true")
    args = parser.parse_args()
    for binary, version in ((args.mihomo, "-v"), (args.sing_box, "version")):
        with binary.open("rb") as file:
            print(f"{binary.name} sha256={hashlib.file_digest(file, 'sha256').hexdigest()}", flush=True)
        subprocess.run([str(binary), version], check=True, timeout=5)
    with ExitStack() as stack:
        root = Path(stack.enter_context(tempfile.TemporaryDirectory(prefix="rl-g3-kernels-")))
        tcp = stack.enter_context(listener(socketserver.ThreadingTCPServer, TCP))
        deny_tcp = stack.enter_context(listener(socketserver.ThreadingTCPServer, TCP))
        udp = stack.enter_context(listener(socketserver.ThreadingUDPServer, UDP))
        deny_udp = stack.enter_context(listener(socketserver.ThreadingUDPServer, UDP))
        server = free_port()
        allow = (tcp, udp)
        if args.remote_rules:
            remote_rules(args, stack, root, tcp, deny_tcp)
            return
        connection = synthetic_connection(server)
        clients = [("mihomo", args.mihomo), ("sing-box", args.sing_box)]
        with running(args.sing_box, "sing-box", upstream(server, allow), root / "upstream", server):
            for kind, binary in clients:
                local = free_port()
                with running(binary, kind, configure(kind, local, connection, allow), root / kind, local):
                    probe(local, tcp)
                    probe(local, udp, True)
                    expect_rejected(local, deny_tcp)
                    expect_rejected(local, deny_udp, True)
                    print(f"{kind}: TCP/UDP echo passed; live unmatched endpoints rejected", flush=True)
        for kind, binary in clients:
            local = free_port()
            with running(binary, kind, configure(kind, local, connection, allow), root / f"{kind}-offline", local):
                expect_rejected(local, tcp)
                expect_rejected(local, udp, True)
                print(f"{kind}: upstream stopped, live TCP/UDP echo has no direct fallback", flush=True)


if __name__ == "__main__":
    main()
