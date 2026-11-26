"""L5 output adapters: translate the PublicPlan plus decrypted in-memory node
snapshots into artifact bytes. No HTTP or disk access — the application layer
owns staging/commit writes.

Two rendering invariants drive this layer:

- Mihomo consumes the compiled ``PublicPlan``; node-link output includes
  share links and QR images for clients using their own routing/DNS;
- every artifact is rendered from the current snapshot only — there is no
  incremental update, so shrinking node sets can never leave stale QR/text
  output behind in a new release.

``TARGETS`` is the output format → TargetDescriptor registry: the only place
that maps an output format onto its emitter and primary-artifact shape. Its
keys must match the capability table in ``shared.capabilities``.
"""

from .mihomo import emit_mihomo
from .singbox import emit_singbox
from .models import (
    ArtifactFailure,
    RenderedArtifact,
    TargetDescriptor,
)

TARGETS: dict[str, TargetDescriptor] = {
    "mihomo": TargetDescriptor(
        emit=emit_mihomo,
        ext=".yaml",
        kind="mihomo_yaml",
        media_type="application/yaml",
        uri_qr=False,
    ),
    "node_links": TargetDescriptor(
        emit=None,
        ext="",
        kind="nodes_text",
        media_type="text/plain",
        uri_qr=True,
    ),
    "singbox": TargetDescriptor(
        emit=emit_singbox,
        ext=".json",
        kind="singbox_json",
        media_type="application/json",
        uri_qr=False,
    ),
}
__all__ = [
    "ArtifactFailure",
    "RenderedArtifact",
    "TARGETS",
    "TargetDescriptor",
]
