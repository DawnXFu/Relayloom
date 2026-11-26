"""Delivery assets: node-import text and per-node QR PNGs.

Adapted from the archived CLI implementation (before desktop migration) — one URI per line in
``nodes.txt``, one PNG per URI — but rendered from the immutable snapshot,
so a shrinking node set can never leave stale QR output in a new release
(a previous audit found stale QR files after node removal).
"""

import io

import segno

from ..core.nodes import ParsedNode
from ..core.node_links import ParsedShareNode

NodeLinkNode = ParsedNode | ParsedShareNode
from .common import conf_node_names, safe_filename_stem, share_uri_with_fragment


def _named_uris(nodes: list[tuple[str, NodeLinkNode]]) -> list[str]:
    """One share link per node with the fragment rewritten to the same
    normalized name the conf/YAML emits — imported records land under
    exactly the names group members reference."""
    conf_names = conf_node_names([name for name, _ in nodes])
    return [
        share_uri_with_fragment(node.raw_uri, conf_names[name])
        for name, node in nodes
    ]


def nodes_text(nodes: list[tuple[str, NodeLinkNode]]) -> bytes:
    """One URI per line; empty collection yields an empty file."""
    text = "\n".join(_named_uris(nodes))
    return (text + "\n").encode("utf-8") if text else b""


def qr_pngs(nodes: list[tuple[str, NodeLinkNode]]) -> list[tuple[str, bytes]]:
    """(filename, png-bytes) pairs in deterministic source order. The
    encoded link matches nodes.txt, so QR- and text-imported records are
    interchangeable."""
    uris = _named_uris(nodes)
    out: list[tuple[str, bytes]] = []
    for index, ((name, _node), uri) in enumerate(zip(nodes, uris), 1):
        stem = safe_filename_stem(name, f"node-{index:02d}")
        buf = io.BytesIO()
        segno.make(uri, error="m").save(
            buf, kind="png", scale=6, border=4
        )
        out.append((f"{index:02d}-{stem}.png", buf.getvalue()))
    return out


