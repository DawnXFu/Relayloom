"""Safe Content-Disposition headers for indexed version downloads."""

from __future__ import annotations

import re
from urllib.parse import quote

from fastapi.responses import Response as BinaryResponse

_NON_ASCII_SAFE = re.compile(r"[^A-Za-z0-9._-]+")


def _ascii_fallback(filename: str) -> str:
    if filename.isascii():
        return filename.replace('"', "_").replace("\\", "_")
    stem, dot, ext = filename.rpartition(".")
    if not dot:
        stem, ext = filename, ""
    skeleton = _NON_ASCII_SAFE.sub("-", stem).strip("-") or "download"
    return f"{skeleton}.{ext}" if ext else skeleton


def file_response(
    payload: bytes, media_type: str, filename: str, *, inline: bool = False
) -> BinaryResponse:
    disposition = "inline" if inline else "attachment"
    ascii_name = _ascii_fallback(filename)
    return BinaryResponse(
        content=payload,
        media_type=media_type,
        headers={
            "Cache-Control": "no-store",
            "Content-Disposition": (
                f'{disposition}; filename="{ascii_name}"; '
                f"filename*=UTF-8''{quote(filename, safe='')}"
            ),
        },
    )
