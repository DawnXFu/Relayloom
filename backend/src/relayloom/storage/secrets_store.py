"""Encrypted-at-rest secret storage (AES-256-GCM).

A single 32-byte master key lives in ``<run_dir>/private/master.key``, created
with owner-only permissions where the OS supports it. Secret payloads (node
URIs) are never written, logged or returned in plaintext; ``seal``/``open``
convert between plaintext and a compact ``v1.<nonce>.<ct+tag>`` string that is
safe to embed in the JSON datastore.
"""

from __future__ import annotations

import os
from pathlib import Path

from cryptography.hazmat.primitives.ciphers.aead import AESGCM

_KEY_LEN = 32
_NONCE_LEN = 12
_PREFIX = "v1."


class SecretBox:
    """Minimal AEAD box over one on-disk master key."""

    def __init__(self, key_path: Path, *, create: bool = True) -> None:
        """Bind the box to the on-disk master key.

        ``create=False`` is the validation mode used before any migration: a
        missing key raises instead of being generated, so an existing sealed
        state can never be silently paired with a different key.
        """
        if create:
            key_path.parent.mkdir(parents=True, exist_ok=True)
        if key_path.exists():
            key = _load_key(key_path)
        elif create:
            key = AESGCM.generate_key(bit_length=_KEY_LEN * 8)
            _write_key(key_path, key)
        else:
            raise FileNotFoundError(f"master key is missing: {key_path}")
        self._aead = AESGCM(key)

    def seal(self, plaintext: str) -> str:
        nonce = os.urandom(_NONCE_LEN)
        ct = self._aead.encrypt(nonce, plaintext.encode("utf-8"), None)
        import base64

        b64 = lambda b: base64.urlsafe_b64encode(b).decode("ascii").rstrip("=")
        return f"{_PREFIX}{b64(nonce)}.{b64(ct)}"

    def open(self, token: str) -> str:
        import base64

        if not token.startswith(_PREFIX):
            raise ValueError("unknown secret token")
        _, nonce_b64, ct_b64 = token.split(".", 2)

        def unb64(s: str) -> bytes:
            return base64.urlsafe_b64decode(s + "=" * (-len(s) % 4))

        pt = self._aead.decrypt(unb64(nonce_b64), unb64(ct_b64), None)
        return pt.decode("utf-8")


def _load_key(path: Path) -> bytes:
    raw = path.read_bytes().strip()
    key = bytes.fromhex(raw.decode("ascii"))
    if len(key) != _KEY_LEN:
        raise ValueError("corrupt master key")
    return key


def _write_key(path: Path, key: bytes) -> None:
    path.write_text(key.hex(), encoding="ascii")
    try:
        os.chmod(path, 0o600)
    except OSError:
        pass  # best-effort; Windows ACLs are already user-scoped
