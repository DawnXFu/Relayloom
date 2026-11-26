"""Airport node regions (issue #35 AC2).

Airport payloads carry no region field: a subscription node is only a name, a
type and an endpoint (see ``core.subscriptions``). Region is therefore derived
from the *display name* — the same string the user sees and the same string
mihomo filters on. Inline source aliases are matched the same way.

Matching is deliberately conservative. A name is assigned a region only when it
contains a standalone region token (``HK``, ``HKG``, ``Hong Kong``) or a full
Chinese region name (``香港``). Names with no such token — ``node-01``,
``MARS-01`` — belong to **no** region, so enabling a whitelist can never sweep
an unlabelled node into it. ASCII tokens require a letter-free boundary on both sides, so ``RUS`` is not
read as ``US`` — while the common ``HK01`` form still counts as Hong Kong.

The generated mihomo ``filter`` uses regex syntax shared with Python. Boundary
checks are written as consuming groups
(``(?:^|[^A-Za-z])TOKEN(?:$|[^A-Za-z])``), and Chinese names are plain
substrings. ``(?i)`` supplies case-insensitivity.
"""

from __future__ import annotations

import re

# code -> (label, ASCII tokens, Chinese names)
REGION_CATALOG: dict[str, tuple[str, tuple[str, ...], tuple[str, ...]]] = {
    "HK": ("香港", ("HK", "HKG", "Hong Kong", "HongKong"), ("香港",)),
    "TW": ("台湾", ("TW", "TWN", "Taiwan"), ("台湾", "台灣")),
    "JP": ("日本", ("JP", "JPN", "Japan"), ("日本",)),
    "SG": ("新加坡", ("SG", "SGP", "Singapore"), ("新加坡", "狮城")),
    "US": ("美国", ("US", "USA", "United States", "America"), ("美国",)),
    "KR": ("韩国", ("KR", "KOR", "Korea"), ("韩国", "韓國")),
    "UK": (
        "英国",
        ("UK", "GB", "GBR", "United Kingdom", "Britain", "England"),
        ("英国", "英國"),
    ),
    "DE": ("德国", ("DE", "DEU", "Germany"), ("德国", "德國")),
    "FR": ("法国", ("FR", "FRA", "France"), ("法国", "法國")),
    "NL": ("荷兰", ("NL", "NLD", "Netherlands"), ("荷兰", "荷蘭")),
    "CA": ("加拿大", ("CA", "CAN", "Canada"), ("加拿大",)),
    "AU": ("澳大利亚", ("AU", "AUS", "Australia"), ("澳大利亚", "澳洲")),
    "RU": ("俄罗斯", ("RU", "RUS", "Russia"), ("俄罗斯", "俄羅斯")),
    "IN": ("印度", ("IN", "IND", "India"), ("印度",)),
    "TR": ("土耳其", ("TR", "TUR", "Turkey", "Türkiye"), ("土耳其",)),
    "AE": ("阿联酋", ("AE", "ARE", "UAE", "United Arab Emirates"), ("阿联酋", "迪拜")),
    "TH": ("泰国", ("TH", "THA", "Thailand"), ("泰国", "泰國")),
    "MY": ("马来西亚", ("MY", "MYS", "Malaysia"), ("马来西亚", "馬來西亞")),
    "PH": ("菲律宾", ("PH", "PHL", "Philippines"), ("菲律宾", "菲律賓")),
    "VN": ("越南", ("VN", "VNM", "Vietnam"), ("越南",)),
    "ID": ("印度尼西亚", ("ID", "IDN", "Indonesia"), ("印尼", "印度尼西亚")),
    "BR": ("巴西", ("BR", "BRA", "Brazil"), ("巴西",)),
}

KNOWN_REGIONS: dict[str, str] = {
    code: label for code, (label, _, _) in REGION_CATALOG.items()
}


def _token_pattern(token: str) -> str:
    # "Hong Kong" also matches "HongKong" / "Hong-Kong" / "Hong_Kong".
    body = r"[\s_-]*".join(re.escape(part) for part in token.split())
    return r"(?:^|[^A-Za-z]){}(?:$|[^A-Za-z])".format(body)


def region_pattern(code: str) -> str:
    """Alternation matching one region's names."""
    _, ascii_tokens, chinese = REGION_CATALOG[code]
    parts = [_token_pattern(token) for token in ascii_tokens]
    # Chinese region names are unambiguous as literal substrings; adding ASCII
    # boundaries would drop names like "香港01".
    parts.extend(re.escape(name) for name in chinese)
    return "|".join(parts)


def region_filter(codes: list[str]) -> str | None:
    """Provider ``filter`` regex for a region whitelist; ``None`` if empty."""
    if not codes:
        return None
    parts = [f"(?:{region_pattern(code)})" for code in codes]
    return "(?i)(?:{})".format("|".join(parts))


def normalize_regions(codes: list[str]) -> list[str]:
    """Upper-case, de-duplicate, reject codes outside the catalog."""
    normalized: list[str] = []
    for raw in codes:
        code = raw.strip().upper()
        if code not in KNOWN_REGIONS:
            raise ValueError(code)
        if code not in normalized:
            normalized.append(code)
    return normalized


def name_in_regions(name: str, codes: list[str]) -> bool:
    """True when ``name`` carries one of the selected region tokens."""
    if not codes:
        return True
    pattern = region_filter(codes)
    assert pattern is not None
    return re.search(pattern, name or "") is not None
