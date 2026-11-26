"""Shared artifact shapes for the output adapters.

``RenderedArtifact.content`` is the only place plaintext configuration (incl.
node credentials) exists, and only inside a running task's memory. The
application layer writes it to the staging directory and computes integrity
metadata; adapters never see paths outside the logical relative name.
"""

from __future__ import annotations

from dataclasses import dataclass, field
from typing import Callable


class ArtifactFailure(Exception):
    """Target render failure with a redacted, contract-safe diagnostic.

    ``code`` is a diagnostic/error vocabulary entry (e.g. TARGET_UNSUPPORTED);
    ``message`` must never contain URIs, UUIDs, keys or paths.
    """

    def __init__(self, code: str, message: str) -> None:
        super().__init__(message)
        self.code = code
        self.message = message

@dataclass(frozen=True)
class RenderedArtifact:
    """One configuration artifact before staging."""

    rel_path: str  # e.g. "shared/mihomo.yaml" or "shared/qr/01-node.png"
    filename: str  # server-controlled download filename
    kind: str  # mihomo_yaml | nodes_text | qr_png
    media_type: str
    content: bytes = field(repr=False)


@dataclass(frozen=True)
class TargetDescriptor:
    """Per-format delivery contract. A missing emitter means node-only
    delivery; config file shape is used only when an emitter is present."""

    emit: Callable | None  # None for node-link/QR output
    ext: str  # primary config file extension, e.g. ".yaml"
    kind: str  # contract artifact kind, e.g. "mihomo_yaml"
    media_type: str
    # Whether this output format includes share-link QR images.
    uri_qr: bool
