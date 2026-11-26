"""Prototype: a controlled REALITY server the kernel can actually authenticate to.

Why this exists: REALITY has no open-source server binary on this machine, and the
card forbids installing a new runtime. The protocol is fully specified by
xray-core + the xtls/reality fork, so the deterministic alternative is to run the
server side in Python:

  shared   = X25519(server_priv, client_ephemeral_pub_from_key_share)
  authKey  = HKDF-SHA256(ikm=shared, salt=ClientHello.random[:20], info="REALITY", 32)
  plain    = AES-256-GCM(authKey).decrypt(nonce=random[20:], ct=session_id, aad=hello_with_zero_sid)
  cert.sig = HMAC-SHA512(authKey, ed25519_pubkey)      <- what the client checks to set Verified

See transport/internet/reality/reality.go:177-199 (client) and
xtls/reality tls.go:245-262 (server) for the exact derivations this mirrors.
"""
from __future__ import annotations

import base64
import hashlib
import hmac
import json
import os
import socket
import ssl

import tls13
import threading
import time
from datetime import datetime, timezone
from pathlib import Path

from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import ed25519, x25519
from cryptography.hazmat.primitives.ciphers.aead import AESGCM
from cryptography.hazmat.primitives.kdf.hkdf import HKDF
from cryptography import x509
from cryptography.x509.oid import NameOID

import harness as proto_run


# ------------------------------------------------------------------ ClientHello

def read_client_hello(sock: socket.socket) -> bytes:
    head = b""
    while len(head) < 5:
        chunk = sock.recv(5 - len(head))
        if not chunk:
            raise EOFError("eof before record header")
        head += chunk
    if head[0] != 0x16:
        raise ValueError(f"not a handshake record: {head[0]:#04x}")
    need = int.from_bytes(head[3:5], "big")
    body = b""
    while len(body) < need:
        chunk = sock.recv(need - len(body))
        if not chunk:
            raise EOFError("eof inside ClientHello")
        body += chunk
    return head + body


def parse_client_hello(record: bytes) -> dict:
    hs = record[5:]
    if hs[0] != 0x01:
        raise ValueError("not a ClientHello")
    body = hs[4:]
    random = body[2:34]
    sid_len = body[34]
    sid = body[35:35 + sid_len]
    p = 35 + sid_len
    n_suites = int.from_bytes(body[p:p + 2], "big")
    suites = [int.from_bytes(body[p + 2 + i:p + 4 + i], "big") for i in range(0, n_suites, 2)]
    p += 2 + n_suites
    p += 1 + body[p]  # compression methods
    ext_total = int.from_bytes(body[p:p + 2], "big")
    p += 2
    end = p + ext_total
    exts: dict[int, bytes] = {}
    sni = None
    alpn: list[str] = []
    key_shares: list[tuple[int, bytes]] = []
    versions: list[int] = []
    sigalgs: list[int] = []
    while p < end:
        etype = int.from_bytes(body[p:p + 2], "big")
        elen = int.from_bytes(body[p + 2:p + 4], "big")
        data = body[p + 4:p + 4 + elen]
        exts[etype] = data
        p += 4 + elen
        if etype == 0x0000:
            ln = int.from_bytes(data[3:5], "big")
            sni = data[5:5 + ln].decode("latin-1")
        elif etype == 0x0010:
            q = 2
            while q < len(data):
                ln = data[q]
                alpn.append(data[q + 1:q + 1 + ln].decode("latin-1"))
                q += 1 + ln
        elif etype == 0x0033:
            q = 2
            while q < len(data):
                group = int.from_bytes(data[q:q + 2], "big")
                klen = int.from_bytes(data[q + 2:q + 4], "big")
                key_shares.append((group, data[q + 4:q + 4 + klen]))
                q += 4 + klen
        elif etype == 0x002b:
            q = 1
            while q < len(data):
                versions.append(int.from_bytes(data[q:q + 2], "big"))
                q += 2
        elif etype == 0x000d:
            q = 2
            while q < len(data):
                sigalgs.append(int.from_bytes(data[q:q + 2], "big"))
                q += 2
    return {
        "raw": hs,
        "random": random,
        "session_id": sid,
        "cipher_suites": [hex(s) for s in suites],
        "sni": sni,
        "alpn": alpn,
        "key_shares": [(hex(g), len(d)) for g, d in key_shares],
        "x25519_share": next((d for g, d in key_shares if g == 0x001D and len(d) == 32), None),
        "versions": [hex(v) for v in versions],
        "sigalgs": [hex(s) for s in sigalgs],
        "extension_ids": [hex(e) for e in exts],
    }



def verify_auth(info: dict, server_priv: x25519.X25519PrivateKey) -> dict:
    peer = x25519.X25519PublicKey.from_public_bytes(info["x25519_share"])
    shared = server_priv.exchange(peer)
    auth_key = HKDF(algorithm=hashes.SHA256(), length=32, salt=info["random"][:20],
                    info=b"REALITY").derive(shared)
    aad = bytearray(info["raw"])
    aad[39:71] = b"\x00" * 32  # client seals with the pre-seal (zeroed) session id as AAD
    plain = AESGCM(auth_key).decrypt(info["random"][20:], info["session_id"], bytes(aad))
    return {
        "auth_key": auth_key,
        "plain": plain,
        "client_version": list(plain[0:3]),
        "client_time": int.from_bytes(plain[4:8], "big"),
        "client_short_id": plain[8:].hex(),
    }


# ------------------------------------------------------------------ cert minting

def mint_cert(sni: str, auth_key: bytes):
    key = ed25519.Ed25519PrivateKey.generate()
    subject = x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, sni)])
    cert = (
        x509.CertificateBuilder()
        .subject_name(subject)
        .issuer_name(subject)
        .public_key(key.public_key())
        .serial_number(x509.random_serial_number())
        .not_valid_before(datetime(2020, 1, 1, tzinfo=timezone.utc))
        .not_valid_after(datetime(2035, 1, 1, tzinfo=timezone.utc))
        .sign(key, None)
    )
    der = bytearray(cert.public_bytes(serialization.Encoding.DER))
    pub = key.public_key().public_bytes_raw()
    # REALITY's "steal oneself" marker: the cert signature IS an HMAC, not a real signature.
    der[-64:] = hmac.new(auth_key, pub, hashlib.sha512).digest()
    return key, bytes(der), pub.hex()


# ------------------------------------------------------------------ server

def serve_reality(name: str, proxy: dict, server_priv: x25519.X25519PrivateKey, run: Path):
    kind = "grpc" if proxy.get("network") == "grpc" else "tcp"
    ls = socket.socket()
    ls.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    ls.bind(("127.0.0.1", proxy["port"]))
    ls.listen(16)
    while True:
        conn, _ = ls.accept()
        conn.settimeout(10.0)
        try:
            record = read_client_hello(conn)
            info = parse_client_hello(record)
            observed = {
                "sni": info["sni"],
                "alpn": info["alpn"],
                "key_shares": info["key_shares"],
                "session_id_len": len(info["session_id"]),
                "session_id_nonzero": any(info["session_id"]),
                "versions": info["versions"],
                "sigalgs": info["sigalgs"],
                "cipher_suites": info["cipher_suites"],
            }
            auth = verify_auth(info, server_priv)
            observed.update({
                "reality_auth": "ok",
                "client_version": auth["client_version"],
                "client_time_utc": auth["client_time"],
                "client_short_id": auth["client_short_id"],
            })
            proto_run.note(name, observed)
            cert_key, cert_der, pub = mint_cert(info["sni"], auth["auth_key"])
            sock = tls13.Stream(conn, record, cert_der, cert_key.sign,
                                "h2" if kind == "grpc" else "http/1.1", defer=True)
            sock.handshake()
            proto_run.note(name, {
                "tls_version": sock.version(),
                "alpn_negotiated": sock.selected_alpn_protocol(),
                "cipher": sock.cipher()[0],
                "cert_ed25519_pub": pub,
                "reality_server_tls": "completed",
                "stage": sock.stage,
            })
            if kind == "tcp":
                proto_run.handle_tls_tcp(sock, name)
            else:
                proto_run.handle_tls_grpc(sock, name)
        except Exception as exc:  # noqa: BLE001 - prototype: record every failure mode
            stage = "?"
            try:
                stage = sock.stage
                alert = sock.client_alert_hex
            except NameError:
                alert = ""
            proto_run.note(name, {"reality_error": repr(exc), "reality_stage": stage,
                                  "client_alert_hex": alert})
            try:
                conn.close()
            except OSError:
                pass


def load_keys(path: Path) -> tuple[x25519.X25519PrivateKey, str]:
    doc = json.loads(path.read_text(encoding="utf-8"))
    priv = x25519.X25519PrivateKey.from_private_bytes(base64.urlsafe_b64decode(doc["priv_b64"] + "="))
    return priv, doc["pub_pbk"]


if __name__ == "__main__":
    key = x25519.X25519PrivateKey.generate()
    pub = base64.urlsafe_b64encode(key.public_key().public_bytes_raw()).decode().rstrip("=")
    out = Path(__file__).resolve().parent / "reality_key.json"
    out.write_text(json.dumps({
        "priv_b64": base64.urlsafe_b64encode(key.private_bytes_raw()).decode().rstrip("="),
        "pub_pbk": pub,
    }, indent=2), encoding="utf-8")
    print("wrote", out, "pbk:", pub)
