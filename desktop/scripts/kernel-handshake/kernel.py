"""Shared plumbing for the kernel handshake check.

Nothing here talks to the product: it discovers the local mihomo binary, drives
its external controller, mints a throwaway certificate and parses ClientHello
bytes. The kernel is only ever *run*, never modified, and every port is bound
to 127.0.0.1 so the check cannot leak traffic off the machine.
"""
from __future__ import annotations

import json
import os
import shutil
import socket
import urllib.parse
import urllib.request
from datetime import datetime, timedelta, timezone
from pathlib import Path

# Observations collected by the controlled servers, keyed by proxy name.
OBS: dict[str, list] = {}

# Candidate local installs, most specific first. ``PC_MIHOMO`` wins over all.
CANDIDATES = (
    r"D:/10_Apps/Network/Clash Verge/verge-mihomo.exe",
    r"C:/Program Files/Clash Verge/verge-mihomo.exe",
    r"C:/Program Files/Clash Verge/verge-mihomo-alpha.exe",
)


def find_kernel() -> str | None:
    explicit = os.environ.get("PC_MIHOMO")
    if explicit:
        return explicit if Path(explicit).is_file() else None
    for cand in CANDIDATES:
        if Path(cand).is_file():
            return cand
    for name in ("mihomo", "mihomo.exe", "verge-mihomo", "verge-mihomo.exe"):
        found = shutil.which(name)
        if found:
            return found
    return None


def kernel_version(kernel: str) -> str | None:
    import subprocess

    try:
        out = subprocess.run([kernel, "-v"], capture_output=True, text=True, timeout=30)
    except (OSError, subprocess.SubprocessError):
        return None
    text = (out.stdout or "") + (out.stderr or "")
    return text.strip().splitlines()[0] if text.strip() else None


def note(name: str, entry: dict) -> None:
    """Record one server-side observation for proxy ``name``."""
    OBS.setdefault(name, []).append(entry)


def free_port() -> int:
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def make_cert(dirpath: Path, names: list[str]) -> tuple[Path, Path]:
    """Self-signed cert covering the synthetic SNI names of the non-REALITY links."""
    from cryptography import x509
    from cryptography.hazmat.primitives import hashes, serialization
    from cryptography.hazmat.primitives.asymmetric import ec
    from cryptography.x509.oid import NameOID

    key = ec.generate_private_key(ec.SECP256R1())
    subject = x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, names[0])])
    san = x509.SubjectAlternativeName([x509.DNSName(n) for n in names])
    now = datetime.now(timezone.utc)
    cert = (
        x509.CertificateBuilder()
        .subject_name(subject)
        .issuer_name(subject)
        .public_key(key.public_key())
        .serial_number(x509.random_serial_number())
        .not_valid_before(now - timedelta(days=1))
        .not_valid_after(now + timedelta(days=30))
        .add_extension(san, critical=False)
        .sign(key, hashes.SHA256())
    )
    cert_path = dirpath / "server.pem"
    key_path = dirpath / "server.key"
    cert_path.write_bytes(cert.public_bytes(serialization.Encoding.PEM))
    key_path.write_bytes(
        key.private_bytes(
            serialization.Encoding.PEM,
            serialization.PrivateFormat.PKCS8,
            serialization.NoEncryption(),
        )
    )
    return cert_path, key_path


def parse_client_hello(buf: bytes) -> dict:
    out: dict = {"bytes": len(buf)}
    try:
        assert buf[0] == 0x16, "not a handshake record"
        assert buf[5] == 0x01, "not a ClientHello"
        p = 9
        ver = buf[p:p + 2].hex()
        p += 2
        random = buf[p:p + 32].hex()
        p += 32
        sid_len = buf[p]
        p += 1
        sid = buf[p:p + sid_len]
        p += sid_len
        cs_len = int.from_bytes(buf[p:p + 2], "big")
        p += 2
        cs = buf[p:p + cs_len]
        p += cs_len
        comp_len = buf[p]
        p += 1 + comp_len
        ext_total = int.from_bytes(buf[p:p + 2], "big")
        p += 2
        end = p + ext_total
        sni = None
        alpn: list[str] = []
        groups: list[str] = []
        versions: list[str] = []
        ext_ids: list[str] = []
        while p + 4 <= end:
            etype = int.from_bytes(buf[p:p + 2], "big")
            elen = int.from_bytes(buf[p + 2:p + 4], "big")
            data = buf[p + 4:p + 4 + elen]
            p += 4 + elen
            ext_ids.append(hex(etype))
            if etype == 0:
                ln = int.from_bytes(data[3:5], "big")
                sni = data[5:5 + ln].decode()
            elif etype == 16:
                q = 2
                while q + 1 <= len(data):
                    ln = data[q]
                    alpn.append(data[q + 1:q + 1 + ln].decode())
                    q += 1 + ln
            elif etype == 43:
                vlen = data[0]
                versions = [hex(int.from_bytes(data[i:i + 2], "big")) for i in range(1, 1 + vlen, 2)]
            elif etype == 51:
                q = 2
                while q + 2 <= len(data):
                    g = int.from_bytes(data[q:q + 2], "big")
                    klen = int.from_bytes(data[q + 2:q + 4], "big")
                    groups.append(hex(g))
                    q += 4 + klen
        out.update({
            "legacy_version": ver,
            "client_random": random,
            "session_id_len": sid_len,
            "session_id_hex": sid.hex(),
            "session_id_nonzero": any(sid),
            "cipher_suites": len(cs) // 2,
            "sni": sni,
            "alpn": alpn,
            "supported_versions": versions,
            "key_share_groups": groups,
            "extension_ids": ext_ids,
        })
    except Exception as exc:  # noqa: BLE001
        out["parse_error"] = repr(exc)
        out["head_hex"] = buf[:64].hex()
    return out


def read_hello(sock: socket.socket, timeout: float = 5.0) -> bytes:
    sock.settimeout(timeout)
    data = b""
    while len(data) < 5:
        chunk = sock.recv(65536)
        if not chunk:
            return data
        data += chunk
    need = 5 + int.from_bytes(data[3:5], "big")
    while len(data) < need:
        chunk = sock.recv(65536)
        if not chunk:
            break
        data += chunk
    return data


def http_get_through(port: int, url: str, timeout: float = 8.0) -> str:
    s = socket.create_connection(("127.0.0.1", port), timeout=timeout)
    try:
        u = urllib.parse.urlsplit(url)
        req = f"GET {u.path or '/'} HTTP/1.1\r\nHost: {u.netloc}\r\nConnection: close\r\n\r\n"
        s.sendall(req.encode())
        chunks = []
        while True:
            b = s.recv(4096)
            if not b:
                break
            chunks.append(b)
        return b"".join(chunks).decode("utf-8", "replace")
    finally:
        s.close()


def controller(port: int, path: str, method: str = "GET", payload=None, timeout: float = 20.0):
    """Call the kernel's external controller without picking up an HTTP proxy."""
    url = f"http://127.0.0.1:{port}{path}"
    data = None if payload is None else json.dumps(payload).encode()
    req = urllib.request.Request(url, data=data, method=method, headers={"Content-Type": "application/json"})
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    try:
        with opener.open(req, timeout=timeout) as r:
            return json.loads(r.read() or b"null")
    except Exception as exc:  # noqa: BLE001
        return {"error": repr(exc)}
