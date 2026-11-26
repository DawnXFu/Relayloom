"""Shared rendering helpers: policy node placeholder and display naming."""

import base64
import json
import re
import unicodedata
from urllib.parse import quote, urlsplit, urlunsplit

from ..core.policy import SOURCE_NODES

def expand_members(members: tuple[str, ...], node_names: list[str]) -> list[str]:
    """Bind the ``source_nodes`` policy placeholder to inline source names."""
    expanded: list[str] = []
    for member in members:
        if member == SOURCE_NODES:
            expanded.extend(node_names)
        else:
            expanded.append(member)
    return expanded

_CONF_NAME_UNSAFE = re.compile(r"[,=\r\n]+")
_CONF_WS = re.compile(r"\s+")


def conf_node_names(aliases: list[str]) -> dict[str, str]:
    """Map display aliases onto unique names valid inside a Shadowrocket
    ``[Proxy Group]`` member list.

    Members are comma-separated bare words, so ``,``/``=``/newlines would
    corrupt the line; whitespace is collapsed for readability. The same
    names are written into the delivered share-link fragments, so a node
    imported from ``nodes.txt``/QR lands under exactly the name the group
    references. Aliases are dict keys; source creation deduplicates names.
    """
    out: dict[str, str] = {}
    taken: set[str] = set()
    for alias in aliases:
        base = (
            _CONF_WS.sub(" ", _CONF_NAME_UNSAFE.sub("-", alias)).strip()[:110]
            or "Proxy"
        )
        candidate, suffix = base, 2
        while candidate in taken:
            candidate = f"{base}-{suffix}"
            suffix += 1
        taken.add(candidate)
        out[alias] = candidate
    return out


def share_uri_with_fragment(uri: str, name: str) -> str:
    """Return ``uri`` with its fragment replaced by ``name``.

    Shadowrocket (and other share-link clients) name the imported record
    after the decoded URI fragment. Rewriting it keeps the delivered node
    records under the same names the generated conf/YAML references —
    a user-renamed alias would otherwise silently detach the node from
    every group that lists it.
    """
    parts = urlsplit(uri)
    if parts.scheme.lower() == "vmess" and parts.username is None:
        try:
            encoded = (parts.netloc + parts.path).lstrip("/")
            payload = base64.urlsafe_b64decode(encoded + "=" * (-len(encoded) % 4))
            document = json.loads(payload.decode("utf-8"))
        except (ValueError, UnicodeDecodeError, json.JSONDecodeError):
            document = None
        if isinstance(document, dict):
            profile_key = next(
                (key for key in ("ps", "remarks", "name") if key in document),
                "ps",
            )
            document[profile_key] = name
            raw = json.dumps(document, separators=(",", ":"), ensure_ascii=False)
            payload = base64.b64encode(raw.encode("utf-8")).decode("ascii").rstrip("=")
            return f"vmess://{payload}"
    return urlunsplit(
        (parts.scheme, parts.netloc, parts.path, parts.query,
         quote(name, safe=""))
    )


_UNSAFE_CHARS = str.maketrans({ch: "-" for ch in '<>:"/\\|?*'})
_NAME_WS = re.compile(r"\s+")

# Windows reserves these DOS basenames, with or without an extension
# ("CON", "con.yaml", "COM1.txt" are all unbindable).
_RESERVED_NAMES = frozenset(
    {"CON", "PRN", "AUX", "NUL"}
    | {f"COM{i}" for i in range(1, 10)}
    | {f"LPT{i}" for i in range(1, 10)}
)

# Cap in code points (not bytes): kept stems stay readable, the extension is
# appended afterwards, and even a 64-code-point CJK stem is well under the
# 255-unit NTFS segment limit and the ~120-character filename budget.
_MAX_STEM_CHARS = 64


def safe_filename_stem(name: str, fallback: str) -> str:
    """Sanitize a display name for a server-controlled filename component.

    Unicode letters/digits — CJK included — are preserved so a Chinese
    source name reaches the download legibly. Safety is kept by construction
    rather than by ASCII folding:

    - NFKC normalisation, then Unicode control/format characters (NUL, CR,
      LF, bidi overrides, …) are removed;
    - path separators and Windows-illegal characters (``<>:"/\\|?*``) become
      ``-``, so the stem can never add a path segment;
    - whitespace runs collapse to one space; leading/trailing dots, spaces,
      hyphens and underscores are stripped (Windows drops trailing dots);
    - the stem is capped at :data:`_MAX_STEM_CHARS` code points;
    - a reserved DOS basename is prefixed with ``_`` (``CON`` →
      ``_CON``) so it stays bindable on Windows;
    - only an empty result falls back to ``fallback``.

    The caller writes artifacts under an indexed version directory; this
    function never returns a separator, so a stem cannot add a path segment.
    """
    normalised = unicodedata.normalize("NFKC", name)
    kept = "".join(
        ch
        for ch in normalised
        if unicodedata.category(ch) not in ("Cc", "Cf")
    )
    stem = _NAME_WS.sub(" ", kept.translate(_UNSAFE_CHARS)).strip(" .-_")
    stem = stem[:_MAX_STEM_CHARS].rstrip(" .-_")
    if not stem:
        return fallback
    if stem.upper() in _RESERVED_NAMES:
        stem = f"_{stem}"
    return stem
