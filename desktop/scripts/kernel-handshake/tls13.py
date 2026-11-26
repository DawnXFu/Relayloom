"""Minimal TLS 1.3 server record layer, hand-rolled.

Why not use ssl/OpenSSL: the REALITY certificate MUST be ed25519 (that is the key REALITY
HMACs as its "steal oneself" proof), but uTLS's Chrome/Firefox fingerprints shipped by the
kernel do not advertise ed25519 in signature_algorithms -- OpenSSL therefore refuses to sign
and answers NO_SUITABLE_SIGNATURE_ALGORITHM. Rewriting the ClientHello is not an option either:
it is covered by the transcript hash, so any edit breaks the client's Finished. Go's client,
however, only checks the CertificateVerify scheme against its OWN supported list
(crypto/tls/handshake_client_tls13.go:550), so a hand-rolled server can legally complete the
handshake with an ed25519 CertificateVerify the client never offered.

Only what this harness needs is implemented: TLS_AES_128_GCM_SHA256, X25519 key share, no PSK,
no client auth, no HRR, no session tickets.
"""
from __future__ import annotations

import os
import hashlib
import hmac
import select
import socket
import ssl
import struct
import threading

ALERTS = {10: "unexpected_message", 20: "bad_record_mac", 40: "handshake_failure",
          42: "bad_certificate", 47: "illegal_parameter", 50: "decode_error",
          51: "decrypt_error", 70: "protocol_version", 109: "missing_extension",
          110: "unsupported_extension", 120: "no_application_protocol"}

SUITE = 0x1301  # TLS_AES_128_GCM_SHA256


def _hmac(key: bytes, msg: bytes) -> bytes:
    return hmac.new(key, msg, hashlib.sha256).digest()


def _expand(secret: bytes, info: bytes, length: int) -> bytes:
    out, block, counter = b"", b"", 1
    while len(out) < length:
        block = _hmac(secret, block + info + bytes([counter]))
        out += block
        counter += 1
    return out[:length]


def expand_label(secret: bytes, label: str, context: bytes, length: int) -> bytes:
    full = b"tls13 " + label.encode()
    info = (length.to_bytes(2, "big") + bytes([len(full)]) + full
            + bytes([len(context)]) + context)
    return _expand(secret, info, length)


def derive_secret(secret: bytes, label: str, transcript: bytes) -> bytes:
    return expand_label(secret, label, hashlib.sha256(transcript).digest(), 32)


def _hs(msg_type: int, body: bytes) -> bytes:
    return bytes([msg_type]) + len(body).to_bytes(3, "big") + body


def _ext(etype: int, data: bytes) -> bytes:
    return etype.to_bytes(2, "big") + len(data).to_bytes(2, "big") + data


class Stream:
    """Socket-ish surface proto_run's handlers use, backed by TLS 1.3 records."""

    def __init__(self, sock: socket.socket, record: bytes, cert_der: bytes,
                 sign, alpn: str | None, defer: bool = False):
        self.sock = sock
        self.record = record
        self.cert_der = cert_der
        self._sign = sign
        self.alpn = alpn
        self.rbuf = b""
        self.rawbuf = b""
        self.seq_out = 0
        self.seq_in = 0
        self.app_out = (b"", b"")
        self.app_in = (b"", b"")
        self.tls_version = "TLSv1.3"
        self.chosen_alpn = None
        self.stage = "init"
        self.client_alert_hex = ""
        if not defer:
            self.handshake()

    # ---------------------------------------------------------------- record io
    def _send_record(self, content_type: int, payload: bytes, key: tuple[bytes, bytes],
                     seq: int, inner_type: int | None = None) -> int:
        if key[0] is None:
            inner = payload
            head = bytes([content_type]) + b"\x03\x03" + len(inner).to_bytes(2, "big")
            self.sock.sendall(head + inner)
            self._check_alert()
            return seq
        key_name, iv = key
        aes = _aesgcm(key_name)
        nonce = bytes(a ^ b for a, b in zip(iv, (b"\x00" * 4 + seq.to_bytes(8, "big"))))
        inner = payload + bytes([inner_type if inner_type is not None else content_type])
        head = b"\x17\x03\x03" + (len(inner) + 16).to_bytes(2, "big")
        self.sock.sendall(head + aes.encrypt(nonce, inner, head))
        self._check_alert()
        return seq + 1

    def _check_alert(self) -> None:
        """Consume immediately-available client bytes and surface a fatal alert."""
        _w = float(os.environ.get("KH_WAIT", "0.35"))
        if _w <= 0:
            return
        try:
            rdy, _, _ = select.select([self.sock], [], [], _w)
            if not rdy:
                return
            data = self.sock.recv(65536)
        except OSError:
            return
        if not data:
            return
        self.rawbuf += data       # raw (still encrypted) bytes for _read_record
        i, seq = 0, self.seq_in
        while i + 5 <= len(data):
            ctype = data[i]
            ln = int.from_bytes(data[i + 3:i + 5], "big")
            body = data[i + 5:i + 5 + ln]
            i += 5 + ln
            if ctype == 0x15 and len(body) >= 2:
                raise ValueError(f"client alert level={body[0]} desc={body[1]} "
                                 f"({ALERTS.get(body[1], 'unknown')})")
            if ctype == 0x17 and self.hs_in_key and len(body) > 16:
                try:
                    aes = _aesgcm(self.hs_in_key)
                    nonce = bytes(a ^ b for a, b in zip(
                        self.hs_in_iv, b"\x00" * 4 + seq.to_bytes(8, "big")))
                    head = b"\x17\x03\x03" + ln.to_bytes(2, "big")
                    pt = aes.decrypt(nonce, body, head).rstrip(b"\x00")
                except Exception:  # noqa: BLE001
                    pt = b""
                seq += 1
                if pt and pt[-1] == 0x15 and len(pt) >= 3:
                    raise ValueError(f"client alert (encrypted) level={pt[0]} desc={pt[1]} "
                                     f"({ALERTS.get(pt[1], 'unknown')})")

    def _read_record(self) -> tuple[int, bytes]:
        while len(self.rawbuf) < 5:
            chunk = self.sock.recv(65536)
            if not chunk:
                raise EOFError("eof in record header")
            self.rawbuf += chunk
        ctype = self.rawbuf[0]
        ln = int.from_bytes(self.rawbuf[3:5], "big")
        while len(self.rawbuf) < 5 + ln:
            chunk = self.sock.recv(65536)
            if not chunk:
                raise EOFError("eof in record body")
            self.rawbuf += chunk
        payload, self.rawbuf = self.rawbuf[5:5 + ln], self.rawbuf[5 + ln:]
        if os.environ.get("KH_TLS_TRACE"):
            print(f"  << rec typ={ctype:#04x} len={ln}", flush=True)
        return ctype, payload

    def _recv_plaintext(self) -> bytes:
        """Next handshake/app plaintext: decrypts 0x17, skips CCS, plaintext 0x16 as-is."""
        while True:
            ctype, payload = self._read_record()
            if ctype == 0x14:
                continue
            if ctype == 0x16:
                return payload
            key = self.app_in[0] if self.app_in[0] else self.hs_in_key
            seq = self.seq_in
            aes = _aesgcm(key)
            nonce = bytes(a ^ b for a, b in zip(self.app_in[1] if self.app_in[0] else self.hs_in_iv,
                                                b"\x00" * 4 + seq.to_bytes(8, "big")))
            head = b"\x17\x03\x03" + len(payload).to_bytes(2, "big")
            plain = aes.decrypt(nonce, payload, head)
            self.seq_in = seq + 1
            if plain:
                inner_type = plain[-1]
                plain = plain[:-1]
                if inner_type == 0x15 and len(plain) >= 2:
                    raise ValueError(f"client alert (encrypted) level={plain[0]} "
                                     f"desc={plain[1]} ({ALERTS.get(plain[1], 'unknown')})")
            return plain

    # ---------------------------------------------------------------- handshake
    def handshake(self) -> None:
        ch = self.record[5:]
        transcript = bytearray(ch)
        body = ch[4:]
        sid_len = body[34]
        client_sid = body[35:35 + sid_len]
        p = 35 + sid_len
        n_suites = int.from_bytes(body[p:p + 2], "big")
        suites = [int.from_bytes(body[p + 2 + i:p + 4 + i], "big") for i in range(0, n_suites, 2)]
        if SUITE not in suites:
            raise ValueError(f"client did not offer {SUITE:#06x}: {[hex(s) for s in suites]}")
        p += 2 + n_suites
        p += 1 + body[p]
        end = p + 2 + int.from_bytes(body[p:p + 2], "big")
        p += 2
        client_share, client_alpn = None, []
        client_sni = False
        while p < end:
            etype = int.from_bytes(body[p:p + 2], "big")
            elen = int.from_bytes(body[p + 2:p + 4], "big")
            data = body[p + 4:p + 4 + elen]
            p += 4 + elen
            if etype == 0x0033:
                q = 2
                while q < len(data):
                    group = int.from_bytes(data[q:q + 2], "big")
                    klen = int.from_bytes(data[q + 2:q + 4], "big")
                    if group == 0x001D and klen == 32:
                        client_share = data[q + 4:q + 4 + klen]
                    q += 4 + klen
            elif etype == 0x0000:
                client_sni = True
            elif etype == 0x0010:
                q = 2
                while q < len(data):
                    ln = data[q]
                    client_alpn.append(data[q + 1:q + 1 + ln].decode("latin-1"))
                    q += 1 + ln
        if client_share is None:
            raise ValueError("no X25519 key share")
        chosen_alpn = self.alpn or (client_alpn[0] if client_alpn else None)
        if os.environ.get("KH_NOALPN"):
            chosen_alpn = None
        self.chosen_alpn = chosen_alpn

        from cryptography.hazmat.primitives.asymmetric import x25519
        eph = x25519.X25519PrivateKey.generate()
        server_share = eph.public_key().public_bytes_raw()
        shared = eph.exchange(x25519.X25519PublicKey.from_public_bytes(client_share))

        # TLS 1.3: server_name ack belongs in EncryptedExtensions, never in ServerHello.
        sh_exts = (_ext(0x002B, b"\x03\x04")
                   + _ext(0x0033, b"\x00\x1d\x00\x20" + server_share))
        sh_body = (b"\x03\x03" + _random32() + bytes([len(client_sid)]) + client_sid
                   + SUITE.to_bytes(2, "big") + b"\x00"
                   + len(sh_exts).to_bytes(2, "big") + sh_exts)
        self.stage = "send_server_hello"
        sh = _hs(0x02, sh_body)
        self.sh_hex = sh.hex()
        self._send_record(0x16, sh, (None, None), 0)
        transcript += sh

        early = _hmac(b"\x00" * 32, b"\x00" * 32)
        hs_secret = _hmac(derive_secret(early, "derived", b""), shared)
        c_hs = derive_secret(hs_secret, "c hs traffic", bytes(transcript))
        s_hs = derive_secret(hs_secret, "s hs traffic", bytes(transcript))
        self.hs_in_key, self.hs_in_iv = _traffic_keys(c_hs)
        s_hs_key, s_hs_iv = _traffic_keys(s_hs)
        seq_out = 0

        ee = b""
        if os.environ.get("KH_EE_UNKNOWN"):
            ee = _ext(0x1234, os.environ["KH_EE_UNKNOWN"].encode().decode("unicode_escape").encode("latin1"))
        if chosen_alpn:
            _n = len(chosen_alpn.encode())
            ee += _ext(0x0010, (1 + _n).to_bytes(2, "big")
                       + bytes([_n]) + chosen_alpn.encode())
        ee_msg = _hs(0x08, len(ee).to_bytes(2, "big") + ee)
        self.ee_hex = ee_msg.hex()
        self.stage = "send_ee"
        seq_out = self._send_record(0x17, ee_msg, (s_hs_key, s_hs_iv), seq_out, inner_type=0x16)
        transcript += ee_msg
        self.stage = "await_cert"

        cert_msg = _hs(0x0B, b"\x00" + (len(self.cert_der) + 5).to_bytes(3, "big")
                       + len(self.cert_der).to_bytes(3, "big") + self.cert_der + b"\x00\x00")
        self.stage = "send_cert"
        seq_out = self._send_record(0x17, cert_msg, (s_hs_key, s_hs_iv), seq_out, inner_type=0x16)
        transcript += cert_msg
        self.stage = "await_cv"

        signed = (b"\x20" * 64 + b"TLS 1.3, server CertificateVerify\x00"
                  + hashlib.sha256(bytes(transcript)).digest())
        self.stage = "sign_certificate_verify"
        sig = self._sign(signed)
        cv_msg = _hs(0x0F, b"\x08\x07" + len(sig).to_bytes(2, "big") + sig)
        self.stage = "send_cv"
        seq_out = self._send_record(0x17, cv_msg, (s_hs_key, s_hs_iv), seq_out, inner_type=0x16)
        transcript += cv_msg
        self.stage = "await_finished"

        finished_key = expand_label(s_hs, "finished", b"", 32)
        verify = _hmac(finished_key, hashlib.sha256(bytes(transcript)).digest())
        self.stage = "send_finished"
        fin_msg = _hs(0x14, verify)
        self.stage = "send_finished2"
        seq_out = self._send_record(0x17, fin_msg, (s_hs_key, s_hs_iv), seq_out, inner_type=0x16)
        transcript += fin_msg
        self.seq_out = seq_out

        # Application traffic secrets use the transcript THROUGH server Finished
        # (RFC 8446 §7.1); the client Finished is a separate transcript entry.
        master = _hmac(derive_secret(hs_secret, "derived", b""), b"\x00" * 32)
        c_app = derive_secret(master, "c ap traffic", bytes(transcript))
        s_app = derive_secret(master, "s ap traffic", bytes(transcript))

        # client flight: (CCS) + Finished under client handshake keys.
        # NOTE: app keys must NOT be installed yet, or _recv_plaintext() would
        # pick them up and the Finished would fail its GCM tag.
        self.stage = "await_client_finished"
        plain = self._recv_plaintext()
        if plain[0] != 0x14:
            raise ValueError(f"expected client Finished, got {plain[0]:#04x} "
                             f"len={len(plain)} hex={plain[:16].hex()}")
        transcript += plain[:4 + int.from_bytes(plain[1:4], "big")]

        self.app_in = _traffic_keys(c_app)
        self.app_out = _traffic_keys(s_app)
        # Each key set restarts its own sequence number (RFC 8446 §5.3).
        self.seq_in = 0
        self.seq_out = 0

        # client Finished was read with handshake keys; switch happens here.
        self.hs_in_key = self.hs_in_iv = None

    # ---------------------------------------------------------------- stream api
    def settimeout(self, value):
        self.sock.settimeout(value)

    def recv(self, n: int) -> bytes:
        while not self.rbuf:
            plain = self._recv_plaintext()
            if plain and plain[0] == 0x17:  # unexpected, treat as app data
                self.rbuf = plain
                break
            if plain and plain[0] == 0x16:
                continue
            self.rbuf = plain
            if not plain:
                return b""
        out, self.rbuf = self.rbuf[:n], self.rbuf[n:]
        return out

    def sendall(self, data: bytes) -> None:
        off = 0
        while off < len(data):
            chunk = data[off:off + 16000]
            self.seq_out = self._send_record(0x17, chunk, self.app_out, self.seq_out)
            off += len(chunk)

    def close(self) -> None:
        try:
            self.sock.close()
        except OSError:
            pass

    def version(self):
        return self.tls_version

    def selected_alpn_protocol(self):
        return self.chosen_alpn

    def cipher(self):
        return ("TLS_AES_128_GCM_SHA256", "TLSv1.3", 128)


# ---------------------------------------------------------------- helpers

def _random32() -> bytes:
    import os
    return os.urandom(32)


def _traffic_keys(secret: bytes) -> tuple[bytes, bytes]:
    return expand_label(secret, "key", b"", 16), expand_label(secret, "iv", b"", 12)


def _aesgcm(key: bytes):
    from cryptography.hazmat.primitives.ciphers.aead import AESGCM
    return AESGCM(key)
