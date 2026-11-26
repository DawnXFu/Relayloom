"""Controlled-server harness for the five promised VLESS combinations.

Everything here is stdlib-only except the self-signed cert (``cryptography`` is
already a backend dev dependency). Each generated proxy gets its own loopback
server that speaks enough of the promised transport to answer the kernel:

  - TLS+TCP / TLS+WS / TLS+gRPC complete a real request end to end
  - the server side records the exact fields the kernel used (SNI, ws path/Host,
    gRPC :path + service, REALITY auth, XTLS Vision framing)
"""
from __future__ import annotations

import hashlib
import json
import os
import queue
import socket
import ssl
import subprocess
import sys
import tempfile
import threading
import time
import urllib.parse
import urllib.request
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
from kernel import (  # noqa: E402
    OBS,
    controller,
    free_port,
    make_cert,
    note,
    parse_client_hello,
    read_hello,
)

# ---------------------------------------------------------------- HPACK

LENS_HEX = (HERE / "huffman_lens.txt").read_text(encoding="utf-8").strip()
LENS = [int(LENS_HEX[i:i + 2], 16) for i in range(0, 512, 2)]
assert len(LENS) == 256


def _canonical_codes(lens):
    codes = [0] * 256
    code, prev = 0, lens[min(range(256), key=lambda s: (lens[s], s))]
    for sym in sorted(range(256), key=lambda s: (lens[s], s)):
        code <<= lens[sym] - prev
        codes[sym] = code
        code += 1
        prev = lens[sym]
    return codes


CODES = _canonical_codes(LENS)


def huffman_decode(data: bytes) -> bytes:
    tree: dict = {}
    for sym, ln in enumerate(LENS):
        node = tree
        for i in range(ln - 1, -1, -1):
            bit = (CODES[sym] >> i) & 1
            node = node.setdefault(bit, {})
        node["sym"] = sym
    out = bytearray()
    node = tree
    nbits = 0
    for byte in data:
        for i in range(7, -1, -1):
            bit = (byte >> i) & 1
            node = node.get(bit)
            if node is None:
                raise ValueError("bad huffman stream")
            if "sym" in node:
                out.append(node["sym"])
                node = tree
                nbits = 0
            nbits += 1
    return bytes(out)


STATIC = [
    (":authority", ""), (":method", "GET"), (":method", "POST"), (":path", "/"),
    (":path", "/index.html"), (":scheme", "http"), (":scheme", "https"),
    (":status", "200"), (":status", "204"), (":status", "206"), (":status", "304"),
    (":status", "400"), (":status", "404"), (":status", "500"), ("accept-charset", ""),
    ("accept-encoding", "gzip, deflate"), ("accept-language", ""), ("accept-ranges", ""),
    ("accept", ""), ("access-control-allow-origin", ""), ("age", ""), ("allow", ""),
    ("authorization", ""), ("cache-control", ""), ("content-disposition", ""),
    ("content-encoding", ""), ("content-language", ""), ("content-length", ""),
    ("content-location", ""), ("content-range", ""), ("content-type", ""), ("cookie", ""),
    ("date", ""), ("etag", ""), ("expect", ""), ("expires", ""), ("from", ""), ("host", ""),
    ("if-match", ""), ("if-modified-since", ""), ("if-none-match", ""), ("if-range", ""),
    ("if-unmodified-since", ""), ("last-modified", ""), ("link", ""), ("location", ""),
    ("max-forwards", ""), ("proxy-authenticate", ""), ("proxy-authorization", ""),
    ("range", ""), ("referer", ""), ("refresh", ""), ("retry-after", ""), ("server", ""),
    ("set-cookie", ""), ("strict-transport-security", ""), ("transfer-encoding", ""),
    ("user-agent", ""), ("vary", ""), ("via", ""), ("www-authenticate", ""),
]


def _varint(buf: bytes, i: int) -> tuple[int, int]:
    val = 0
    shift = 0
    while True:
        b = buf[i]
        i += 1
        val |= (b & 0x7F) << shift
        if not b & 0x80:
            return val, i
        shift += 7


def _read_int(buf: bytes, i: int, prefix: int) -> tuple[int, int]:
    """RFC 7541 integer with an N-bit prefix (the prefix bits are already masked off)."""
    mask = (1 << prefix) - 1
    val = buf[i] & mask
    i += 1
    if val < mask:
        return val, i
    shift = 0
    while True:
        b = buf[i]
        i += 1
        val += (b & 0x7F) << shift
        shift += 7
        if not b & 0x80:
            return val, i


def _str(buf: bytes, i: int) -> tuple[str, int]:
    huff = bool(buf[i] & 0x80)
    ln, i = _read_int(buf, i, 7)
    raw = huffman_decode(buf[i:i + ln]) if huff else buf[i:i + ln]
    return raw.decode("latin-1"), i + ln


def hpack_decode(block: bytes, dynamic: list) -> list[tuple[str, str]]:
    fields: list[tuple[str, str]] = []
    i = 0
    while i < len(block):
        b = block[i]
        if b & 0x80:
            idx, i = _read_int(block, i, 7)
            fields.append((STATIC + dynamic)[idx - 1])
        elif b & 0x40:
            idx, i = _read_int(block, i, 6)
            if idx:
                name = (STATIC + dynamic)[idx - 1][0]
            else:
                name, i = _str(block, i)
            value, i = _str(block, i)
            dynamic.insert(0, (name, value))
            fields.append((name, value))
        elif b & 0x20:
            _, i = _read_int(block, i, 5)
        else:
            idx, i = _read_int(block, i, 4)
            if idx:
                name = (STATIC + dynamic)[idx - 1][0]
            else:
                name, i = _str(block, i)
            value, i = _str(block, i)
            fields.append((name, value))
    return fields


def hpack_literal(name: str, value: str) -> bytes:
    out = b"\x00"
    out += bytes([len(name)]) + name.encode()
    out += bytes([len(value)]) + value.encode()
    return out


# ---------------------------------------------------------------- VLESS

def parse_vless_header(buf: bytes):
    if len(buf) < 18:
        return None
    version = buf[0]
    uuid_ = buf[1:17].hex()
    addon_len = buf[17]
    p = 18
    if len(buf) < p + addon_len + 2:
        return None
    p += addon_len
    cmd = buf[p]
    p += 1
    port = int.from_bytes(buf[p:p + 2], "big")
    p += 2
    atyp = buf[p]
    p += 1
    if atyp == 1:
        if len(buf) < p + 4:
            return None
        addr = socket.inet_ntoa(buf[p:p + 4])
        p += 4
    elif atyp == 2:
        ln = buf[p]
        p += 1
        if len(buf) < p + ln:
            return None
        addr = buf[p:p + ln].decode()
        p += ln
    elif atyp == 3:
        if len(buf) < p + 16:
            return None
        addr = socket.inet_ntop(socket.AF_INET6, buf[p:p + 16])
        p += 16
    else:
        return None
    return {
        "version": version,
        "uuid": uuid_,
        "addon_len": addon_len,
        "addon_hex": buf[18:18 + addon_len].hex(),
        "flow": buf[18:18 + addon_len].decode("latin-1"),
        "command": cmd,
        "target_port": port,
        "addr_type": atyp,
        "target_addr": addr,
    }, p, buf[p:]


class Stream:
    """Duplex byte stream handed to the VLESS relay."""

    def recv(self, n: int) -> bytes:  # pragma: no cover - overridden
        raise NotImplementedError

    def sendall(self, data: bytes) -> None:  # pragma: no cover - overridden
        raise NotImplementedError

    def close(self) -> None:  # pragma: no cover - overridden
        raise NotImplementedError


class TlsStream(Stream):
    def __init__(self, sock: ssl.SSLSocket):
        self.sock = sock
        self.pending = b""
        self.sent_vless_header = False

    def feed(self, data: bytes):
        self.pending += data

    def with_vless_header(self, data: bytes) -> bytes:
        if self.sent_vless_header or not data:
            return data
        self.sent_vless_header = True
        return b"\x00\x00" + data

    def recv(self, n: int) -> bytes:
        if self.pending:
            chunk, self.pending = self.pending[:n], self.pending[n:]
            return chunk
        try:
            return self.sock.recv(n)
        except (TimeoutError, socket.timeout):
            return b""

    def sendall(self, data: bytes) -> None:
        self.sock.sendall(self.with_vless_header(data))

    def close(self) -> None:
        try:
            self.sock.close()
        except OSError:
            pass


class WsStream(TlsStream):
    def __init__(self, sock: ssl.SSLSocket):
        super().__init__(sock)
        self.rbuf = b""

    def _frame(self, data: bytes) -> bytes:
        header = bytes([0x82])
        n = len(data)
        if n < 126:
            header += bytes([n])
        elif n < 65536:
            header += bytes([126]) + n.to_bytes(2, "big")
        else:
            header += bytes([127]) + n.to_bytes(8, "big")
        return header + data

    def sendall(self, data: bytes) -> None:
        data = self.with_vless_header(data)
        for i in range(0, len(data), 16000):
            self.sock.sendall(self._frame(data[i:i + 16000]))

    def recv(self, n: int) -> bytes:
        if self.pending:
            chunk, self.pending = self.pending[:n], self.pending[n:]
            return chunk
        while True:
            frame = self._read_frame()
            if frame is None:
                return b""
            if frame:
                self.pending = frame
                chunk, self.pending = self.pending[:n], self.pending[n:]
                return chunk

    def _read_exact(self, n: int) -> bytes:
        out = b""
        if self.rbuf:
            out, self.rbuf = self.rbuf[:n], self.rbuf[n:]
        while len(out) < n:
            chunk = self.sock.recv(n - len(out))
            if not chunk:
                return out
            out += chunk
        return out

    def _read_frame(self):
        head = self._read_exact(2)
        if len(head) < 2:
            return None
        opcode = head[0] & 0x0F
        masked = bool(head[1] & 0x80)
        ln = head[1] & 0x7F
        if ln == 126:
            ln = int.from_bytes(self._read_exact(2), "big")
        elif ln == 127:
            ln = int.from_bytes(self._read_exact(8), "big")
        mask = self._read_exact(4) if masked else b""
        payload = self._read_exact(ln)
        if masked:
            payload = bytes(b ^ mask[i % 4] for i, b in enumerate(payload))
        if opcode == 0x8:
            return None
        if opcode == 0x9:
            self.sock.sendall(bytes([0x8A, len(payload)]) + payload)
            return b""
        if opcode == 0xA:
            return b""
        return payload


class GrpcStream(Stream):
    """VLESS bytes <-> gRPC DATA frames carrying protobuf Hunk{bytes data = 1}."""

    def __init__(self, sock: ssl.SSLSocket, h2):
        self.sock = sock
        self.h2 = h2
        self.q: queue.Queue = queue.Queue()
        self.sent_header = False
        self.closed = False
        self.pending = b""

    def push(self, data: bytes):
        self.q.put(data)

    def recv(self, n: int) -> bytes:
        if self.pending:
            chunk, self.pending = self.pending[:n], self.pending[n:]
            return chunk
        try:
            data = self.q.get(timeout=8.0)
        except queue.Empty:
            return b""
        if not data:
            return b""
        self.pending = data
        chunk, self.pending = self.pending[:n], self.pending[n:]
        return chunk

    def sendall(self, data: bytes) -> None:
        if not self.sent_header:
            data = b"\x00\x00" + data  # VLESS response header
            self.sent_header = True
        msg = b"\x0a" + bytes([len(data)]) + data if len(data) < 127 else None
        if msg is None:
            # length-prefixed varint
            ln = len(data)
            v = bytearray()
            while True:
                b = ln & 0x7F
                ln >>= 7
                v.append(b | (0x80 if ln else 0))
                if not ln:
                    break
            msg = b"\x0a" + bytes(v) + data
        frame = b"\x00" + len(msg).to_bytes(4, "big") + msg
        self.h2.send_frame(0x00, 0x00, 1, frame)

    def close(self) -> None:
        if not self.closed:
            self.closed = True
            try:
                self.h2.send_frame(0x00, 0x01, 1, b"")
            except OSError:
                pass


class H2:
    def __init__(self, sock: ssl.SSLSocket):
        self.sock = sock
        self.lock = threading.Lock()

    def send_frame(self, typ: int, flags: int, sid: int, payload: bytes) -> None:
        head = len(payload).to_bytes(3, "big") + bytes([typ, flags]) + sid.to_bytes(4, "big")
        with self.lock:
            self.sock.sendall(head + payload)

    def send_settings(self):
        self.send_frame(0x04, 0x00, 0, b"")

    def send_response_headers(self):
        block = b"\x88" + hpack_literal("content-type", "application/grpc") + hpack_literal("grpc-encoding", "identity")
        self.send_frame(0x01, 0x04, 1, block)


# ---------------------------------------------------------------- servers

# ``OBS`` / ``note`` come from kernel.py so reality.py records into the same list.


def relay(stream: Stream, header: dict, leftover: bytes, name: str, vision: bool = False) -> None:
    """Connect to the VLESS target, replay leftover, pump bytes both ways.

    With ``vision`` the XTLS Vision framing (mihomo ``transport/vless/vision``)
    is honoured: client frames carry ``[uuid 16][cmd][contentLen 2][paddingLen 2]``
    on the first frame and ``[cmd][contentLen 2][paddingLen 2]`` afterwards, and
    the server must answer with the same layout before falling back to raw bytes.
    """
    entry = dict(header)
    entry["payload_head"] = leftover[:80].decode("latin-1")
    try:
        upstream = socket.create_connection((header["target_addr"], header["target_port"]), timeout=6)
    except OSError as exc:
        entry["upstream_error"] = repr(exc)
        note(name, entry)
        stream.close()
        return
    note(name, entry)
    uuid = bytes.fromhex(header["uuid"]) if vision else b""
    first_out = {"done": False}

    def vision_frames(initial: bytes) -> None:
        buf = initial
        first = True
        while True:
            need = 21 if first else 5
            while len(buf) < need:
                chunk = stream.recv(8192)
                if not chunk:
                    return
                buf += chunk
            if first:
                first = False
                if buf[:16] != uuid:
                    note(name, {"vision_uuid_mismatch": buf[:16].hex()})
                cmd = buf[16]
                clen = int.from_bytes(buf[17:19], "big")
                plen = int.from_bytes(buf[19:21], "big")
                buf = buf[21:]
            else:
                cmd = buf[0]
                clen = int.from_bytes(buf[1:3], "big")
                plen = int.from_bytes(buf[3:5], "big")
                buf = buf[5:]
            while len(buf) < clen + plen:
                chunk = stream.recv(8192)
                if not chunk:
                    return
                buf += chunk
            if clen:
                upstream.sendall(buf[:clen])
            buf = buf[clen + plen:]
            note(name, {"vision_frame": {"command": cmd, "content_len": clen, "padding_len": plen}})
            if cmd in (0x01, 0x02):        # paddingEnd / paddingDirect -> raw from here
                if buf:
                    upstream.sendall(buf)
                break
        while True:
            chunk = stream.recv(8192)
            if not chunk:
                return
            upstream.sendall(chunk)

    def up():
        try:
            if vision:
                vision_frames(leftover)
                return
            if leftover:
                upstream.sendall(leftover)
            while True:
                data = stream.recv(8192)
                if not data:
                    break
                upstream.sendall(data)
        except (OSError, ValueError):
            pass
        finally:
            try:
                upstream.shutdown(socket.SHUT_WR)
            except OSError:
                pass

    def down():
        total = 0
        try:
            while True:
                data = upstream.recv(8192)
                if not data:
                    break
                total += len(data)
                note(name, {"relayed_back_bytes": total})
                if vision and not first_out["done"]:
                    first_out["done"] = True
                    data = uuid + b"\x01" + len(data).to_bytes(2, "big") + b"\x00\x00" + data
                    note(name, {"vision_server_frame": {
                        "command": 0x01, "content_len": total, "padding_len": 0}})
                stream.sendall(data)
        except OSError:
            pass
        finally:
            note(name, {"relayed_back_bytes": total})
            stream.close()
            upstream.close()

    threading.Thread(target=up, daemon=True).start()
    down()


def handle_tls_tcp(sock: ssl.SSLSocket, name: str):
    stream = TlsStream(sock)
    buf = b""
    while True:
        data = stream.recv(4096)
        if os.environ.get("KH_TRACE") and data:
            print(f"  [{name}] first bytes {data[:48].hex()}", flush=True)
        if os.environ.get("KH_DUMP"):
            with open(os.environ["KH_DUMP"], "ab") as fh:
                fh.write(data)
        if not data:
            note(name, {"error": "connection closed before VLESS header"})
            return
        buf += data
        parsed = parse_vless_header(buf)
        if parsed:
            header, consumed, leftover = parsed
            relay(stream, header, leftover, name,
                  vision=("xtls-rprx-vision" in header.get("flow", "")))
            return


def handle_tls_ws(sock: ssl.SSLSocket, name: str):
    buf = b""
    sock.settimeout(6.0)
    while b"\r\n\r\n" not in buf:
        chunk = sock.recv(4096)
        if not chunk:
            note(name, {"error": "closed before ws handshake"})
            return
        buf += chunk
    head, rest = buf.split(b"\r\n\r\n", 1)
    lines = head.decode("latin-1").split("\r\n")
    request_line = lines[0]
    headers = {}
    for line in lines[1:]:
        if ":" in line:
            k, v = line.split(":", 1)
            headers[k.strip().lower()] = v.strip()
    note(name, {
        "request_line": request_line,
        "path": request_line.split(" ")[1],
        "host_header": headers.get("host"),
        "upgrade": headers.get("upgrade"),
        "sec_websocket_protocol": headers.get("sec-websocket-protocol"),
        "sec_websocket_extension": headers.get("sec-websocket-extension"),
    })
    key = headers.get("sec-websocket-key", "")
    accept = __import__("base64").b64encode(
        hashlib.sha1((key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11").encode()).digest()
    ).decode()
    sock.sendall(
        (
            "HTTP/1.1 101 Switching Protocols\r\n"
            "Upgrade: websocket\r\nConnection: Upgrade\r\n"
            f"Sec-WebSocket-Accept: {accept}\r\n\r\n"
        ).encode()
    )
    stream = WsStream(sock)
    stream.rbuf = rest
    header_buf = b""
    while True:
        frame = stream._read_frame()
        if frame is None:
            note(name, {"error": "closed before vless header over ws"})
            return
        header_buf += frame
        parsed = parse_vless_header(header_buf)
        if parsed:
            break
    header, consumed, leftover = parsed
    relay(stream, header, leftover, name)


def handle_tls_grpc(sock: ssl.SSLSocket, name: str):
    h2 = H2(sock)
    sock.settimeout(8.0)
    preface = b""
    while len(preface) < 24:
        chunk = sock.recv(24 - len(preface))
        if not chunk:
            note(name, {"error": "closed before h2 preface"})
            return
        preface += chunk
    if preface != b"PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n":
        note(name, {"error": "not an h2 preface", "hex": preface.hex()})
        return
    note(name, {"h2_preface": preface.decode("latin-1").replace("\r\n", "\\r\\n")})
    h2.send_settings()
    dynamic: list = []
    stream = GrpcStream(sock, h2)
    buf = b""
    responded = False
    started = False
    acc = b""
    header_obs: dict = {}

    def read_exact(n: int) -> bytes:
        nonlocal buf
        while len(buf) < n:
            chunk = sock.recv(65536)
            if not chunk:
                raise ConnectionError("eof")
            buf += chunk
        out, buf = buf[:n], buf[n:]
        return out

    try:
        while True:
            head = read_exact(9)
            ln = int.from_bytes(head[0:3], "big")
            typ, flags = head[3], head[4]
            sid = int.from_bytes(head[5:9], "big") & 0x7FFFFFFF
            payload = read_exact(ln) if ln else b""
            if os.environ.get("KH_TRACE"):
                print(f"  << frame typ={typ:#04x} flags={flags} sid={sid} len={ln} head={payload[:24].hex()}", flush=True)
            if typ == 0x04:  # SETTINGS
                if not flags & 0x01:
                    h2.send_frame(0x04, 0x01, 0, b"")
            elif typ == 0x01:  # HEADERS
                fields = hpack_decode(payload, dynamic)
                header_obs.update({k: v for k, v in fields})
                note(name, {"h2_request_headers": header_obs})
                if not responded:
                    h2.send_response_headers()
                    responded = True
            elif typ == 0x00:  # DATA
                msg = payload
                while len(msg) >= 5:
                    mlen = int.from_bytes(msg[1:5], "big")
                    body = msg[5:5 + mlen]
                    msg = msg[5 + mlen:]
                    if not body:
                        continue
                    # protobuf Hunk: field 1 (0x0a) len <varint> bytes
                    i = 0
                    while i < len(body):
                        if body[i] != 0x0A:
                            break
                        vlen, i2 = _varint(body, i + 1)
                        chunk = body[i2:i2 + vlen]
                        acc += chunk
                        stream.push(chunk)
                        i = i2 + vlen
                if not responded:
                    continue
                if not started:
                    parsed = parse_vless_header(acc)
                    if parsed:
                        header, consumed, leftover = parsed
                        note(name, {"vless_over_grpc": header})
                        started = True
                        threading.Thread(target=relay, args=(stream, header, leftover, name), daemon=True).start()
                        responded = True
            elif typ == 0x06:  # PING
                h2.send_frame(0x06, 0x01, 0, payload)
    except (ConnectionError, OSError, ssl.SSLError) as exc:
        note(name, {"h2_reader_end": repr(exc)})


def serve(name: str, proxy: dict, cert: Path, key: Path):
    kind = "grpc" if proxy.get("network") == "grpc" else "ws" if proxy.get("network") == "ws" else "tcp"
    ls = socket.socket()
    ls.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    ls.bind(("127.0.0.1", proxy["port"]))
    ls.listen(16)
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    ctx.load_cert_chain(str(cert), str(key))
    ctx.set_alpn_protocols(["h2"] if kind == "grpc" else ["http/1.1"])

    def sni_cb(sslobj, server_name, _ctx):
        note(name, {"sni_tls_callback": server_name})
        return None

    ctx.sni_callback = sni_cb
    while True:
        conn, _ = ls.accept()
        try:
            tls = ctx.wrap_socket(conn, server_side=True)
            note(name, {"tls_version": tls.version(), "alpn_negotiated": tls.selected_alpn_protocol(),
                        "cipher": tls.cipher()[0] if tls.cipher() else None})
            if kind == "tcp":
                handle_tls_tcp(tls, name)
            elif kind == "ws":
                handle_tls_ws(tls, name)
            else:
                handle_tls_grpc(tls, name)
        except (ssl.SSLError, OSError) as exc:
            note(name, {"tls_error": repr(exc)})


def _serve_reality(name: str, proxy: dict, run: Path):
    """REALITY server side lives in reality.py (python port of xtls/reality)."""
    import reality

    priv, _pub = reality.load_keys(HERE / "reality_key.json")
    reality.serve_reality(name, proxy, priv, run)


def observe_reality(name: str, proxy: dict):
    ls = socket.socket()
    ls.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    ls.bind(("127.0.0.1", proxy["port"]))
    ls.listen(16)
    while True:
        conn, _ = ls.accept()
        try:
            hello = read_hello(conn)
            note(name, {"client_hello": parse_client_hello(hello), "hello_hex_head": hello[:80].hex()})
            # send nothing: REALITY auth cannot be acknowledged without the private key
            time.sleep(0.6)
        except OSError as exc:
            note(name, {"reality_error": repr(exc)})
        finally:
            try:
                conn.close()
            except OSError:
                pass


# ---------------------------------------------------------------- orchestration

PROBE_BODY = b"pc-kernel-handshake-target-ok"


def start_target() -> tuple:
    """Loopback HTTP server the tunnels relay to; returns (server, probe_url)."""
    import http.server

    class Target(http.server.BaseHTTPRequestHandler):
        def _reply(self):
            self.send_response(200)
            self.send_header("Content-Type", "text/plain")
            self.send_header("Content-Length", str(len(PROBE_BODY)))
            self.send_header("Connection", "close")
            self.end_headers()
            self.close_connection = True
            if self.command != "HEAD":
                self.wfile.write(PROBE_BODY)

        def do_GET(self):  # noqa: N802
            self._reply()

        def do_HEAD(self):  # noqa: N802
            self._reply()

        def log_message(self, *a):
            pass

    server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Target)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    return server, f"http://127.0.0.1:{server.server_port}/kernel-probe"


def start_servers(proxies: list[dict], run: Path, cert, key) -> None:
    """One controlled loopback server per artifact proxy, on the proxy's own port."""
    for p in proxies:
        if "reality-opts" in p:
            threading.Thread(target=_serve_reality, args=(p["name"], p, run), daemon=True).start()
        else:
            threading.Thread(target=serve, args=(p["name"], p, cert, key), daemon=True).start()
    time.sleep(0.3)


def build_config(proxies: list[dict], mixed: int, ctl: int, first: str | None = None) -> dict:
    return {
        "mixed-port": mixed,
        "external-controller": f"127.0.0.1:{ctl}",
        "allow-lan": False, "bind-address": "127.0.0.1", "mode": "rule", "log-level": "debug",
        "ipv6": False, "tun": {"enable": False}, "dns": {"enable": False},
        "profile": {"store-selected": False, "store-fake-ip": False},
        "proxies": proxies,
        "proxy-groups": [{"name": "PROBE", "type": "select", "proxies": [p["name"] for p in proxies]}],
        "rules": [f"MATCH,{first or proxies[0]['name']}"],
    }


def start_kernel(kernel: str, run: Path, cfg: dict) -> tuple:
    """Write the config, start the kernel in its own dir with TUN off; returns (proc, cfg_path)."""
    cfg_path = run / "config.json"
    cfg_path.write_text(json.dumps(cfg, indent=2), encoding="utf-8")
    log = (run / "kernel.log").open("w", encoding="utf-8")
    proc = subprocess.Popen([kernel, "-d", str(run), "-f", str(cfg_path)], stdout=log, stderr=subprocess.STDOUT)
    return proc, cfg_path


def wait_controller(ctl: int, budget: float = 20.0) -> bool:
    """Wait for the controller to answer, but never longer than ``budget`` seconds in total."""
    deadline = time.monotonic() + budget
    while time.monotonic() < deadline:
        if controller(ctl, "/version", timeout=1.0).get("version"):
            return True
        time.sleep(0.1)
    return False


def stop_kernel(proc, run: Path) -> str:
    proc.terminate()
    try:
        proc.wait(timeout=8)
    except subprocess.TimeoutExpired:
        proc.kill()
    log_path = run / "kernel.log"
    try:
        return log_path.read_text(encoding="utf-8", errors="replace")
    except OSError:
        return ""


def probe_proxies(proxies: list[dict], ctl: int, target_url: str, cfg: dict, cfg_path: Path,
                  settle: float = 1.5) -> dict:
    """Route the kernel's delay probe through each proxy in turn and record what the servers saw."""
    results: dict = {}
    for p in proxies:
        cfg["rules"] = [f"MATCH,{p['name']}"]
        cfg_path.write_text(json.dumps(cfg, indent=2), encoding="utf-8")
        controller(ctl, "/configs?force=true", "PUT", {"path": str(cfg_path)})
        time.sleep(0.4)
        before = len(OBS.get(p["name"], []))
        delay = controller(
            ctl,
            f"/proxies/{urllib.parse.quote(p['name'])}/delay?url={urllib.parse.quote(target_url, safe='')}&timeout=5000",
        )
        time.sleep(settle)
        results[p["name"]] = {"delay": delay, "observed": OBS.get(p["name"], [])[before:]}
    return results

