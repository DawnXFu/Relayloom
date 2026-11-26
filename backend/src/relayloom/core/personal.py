"""Personal exceptions layer.

The personal table is a small, user-editable set of rules that sits between the
private-network preamble and the first ``rule_set`` of a policy document.  The
semantics here are the backend twin of the desktop composer
(``desktop/src/features/policy/templates.ts``): a rule key is ``(type, value)``,
keys present in the table are removed from the document (enabled or not, so
disabling actually disables), literals covered by an enabled ``domain_suffix``
are removed too, and enabled rules are spliced in after the private preamble.

Nothing here touches storage; ``application.personal`` owns persistence.
"""

from __future__ import annotations

from typing import Any, Iterable

from .policy import _is_private_literal, _suffix_shadows

# Rule types a personal exception may use. ``match`` and ``rule_set`` are not
# personal: they belong to the document body.
PERSONAL_RULE_TYPES = (
    "domain",
    "domain_suffix",
    "domain_keyword",
    "process_name",
    "ip_cidr",
    "ip_cidr6",
)

DOMAIN_TYPES = frozenset({"domain", "domain_suffix", "domain_keyword"})

# Longest accepted value; matches the contract's OrderedRule.value bound.
MAX_VALUE = 1024
MAX_TARGET = 120
MAX_NOTE = 256

# The nine rules that the desktop used to splice in from
# ``templates/personal.json``.  Kept byte-for-byte identical (type/value/target)
# and guarded by a pytest assertion against that file.
_BUILTIN_NINE = (
    ("domain_suffix", "cug.edu.cn", "DIRECT", "内建：学术/校园直连（规格 L58）"),
    ("domain_suffix", "sciencedirect.com", "DIRECT", "内建：学术库直连（规格 L58）"),
    ("domain_suffix", "oray.com", "DIRECT", "内建：向日葵远控直连（规格 L58）"),
    ("domain_suffix", "oray.net", "DIRECT", "内建：向日葵远控直连（规格 L58）"),
    ("domain_suffix", "orayimg.com", "DIRECT", "内建：向日葵远控直连（规格 L58）"),
    ("domain_keyword", "sunlogin", "DIRECT", "内建：向日葵远控直连（规格 L58）"),
    ("process_name", "AweSun.exe", "DIRECT", "内建：向日葵客户端直连（规格 L58）"),
    (
        "process_name",
        "SunloginClient.exe",
        "DIRECT",
        "内建：向日葵客户端直连（规格 L58）",
    ),
    (
        "domain_keyword",
        "zhehentiaohe",
        "PROXY",
        "来源不明（2026-11-16 从旧 Clash 配置迁入），方向与其他 8 条相反，待清理",
    ),
)

_FEISHU = (
    "feishu.cn",
    "larksuite.com",
    "feishucdn.com",
    "feishupkg.com",
)

# Domestic AI sites the user reaches without the proxy (2026-11-17 decision:
# reachable domestically, so they must not burn quota).  Full subdomains or
# vendor-owned domains only — never a bare aliyun.com / tencent.com /
# baidu.com / google.com.
_DOMESTIC_AI = (
    "modelscope.cn",
    "deepseek.com",
    "doubao.com",
    "moonshot.cn",
    "tongyi.aliyun.com",
    "yiyan.baidu.com",
    "chatglm.cn",
    "bigmodel.cn",
    "minimaxi.com",
    "hailuoai.com",
    "yuanbao.tencent.com",
    "xfyun.cn",
    "stepfun.com",
    "kling.ai",
    "klingai.com",
    "vidu.com",
    "vidu.cn",
)

_ACADEMIC = (
    "ieee.org",
    "acm.org",
    "springer.com",
    "nature.com",
    "wiley.com",
    "tandfonline.com",
    "jstor.org",
    "arxiv.org",
)

# #35: Steam store/community moved from PROXY to the purpose group.  The
# literal is the group name shipped by geo-split.json / policy_seed.py.
STEAM_GAME_GROUP = "GAME"

STEAM_GAME_NOTE = "Steam 商店/社区走游戏组（#35）"

_STEAM_PROXY = (
    "steamcommunity.com",
    "store.steampowered.com",
    "steampowered.com",
)

_STEAM_DIRECT = (
    "steamcontent.com",
    "steamstatic.com",
    "akamaihd.net",
)


def _builtin(
    type_: str, value: str, target: str, note: str
) -> dict[str, Any]:
    return {
        "type": type_,
        "value": value,
        "target": target,
        "note": note,
        "enabled": True,
        "source": "builtin",
    }


def _default_rules() -> list[dict[str, Any]]:
    rules = [_builtin(*spec) for spec in _BUILTIN_NINE]
    for value in _FEISHU:
        rules.append(
            _builtin("domain_suffix", value, "DIRECT", "飞书直连（规格 L58）")
        )
    for value in _DOMESTIC_AI:
        rules.append(
            _builtin(
                "domain_suffix",
                value,
                "DIRECT",
                "国内 AI 站点直连（用户 2026-11-17 口径：国内可达，不耗额度）",
            )
        )
    for value in _ACADEMIC:
        rules.append(
            _builtin("domain_suffix", value, "DIRECT", "学术站点补充直连（规格 L58）")
        )
    for value in _STEAM_PROXY:
        rules.append(
            _builtin(
                "domain_suffix",
                value,
                STEAM_GAME_GROUP,
                STEAM_GAME_NOTE,
            )
        )
    for value in _STEAM_DIRECT:
        rules.append(
            _builtin(
                "domain_suffix",
                value,
                "DIRECT",
                "Steam 下载 CDN 直连（规格 L58；akamaihd.net 是通用 CDN）",
            )
        )
    return rules


DEFAULT_PERSONAL_RULES: list[dict[str, Any]] = _default_rules()


def normalize_value(rule_type: str, value: str) -> str:
    """Normalization used for key and conflict comparison."""
    text = (value or "").strip()
    if rule_type in DOMAIN_TYPES:
        return text.lower().rstrip(".")
    return text


def _key(rule: dict[str, Any]) -> tuple[str, str]:
    return (
        str(rule.get("type")),
        normalize_value(str(rule.get("type")), str(rule.get("value") or "")),
    )


def _is_local_rule(rule: dict[str, Any]) -> bool:
    """Mirror of the desktop ``isPrivateRule`` used to find the splice point."""
    rule_type = rule.get("type")
    if rule_type in ("domain", "domain_suffix"):
        value = str(rule.get("value") or "").lower().rstrip(".")
        return value in ("lan", "local") or _is_private_literal(rule)
    return _is_private_literal(rule)


def _covered_by_suffix(value: str, suffixes: set[str]) -> bool:
    literal = (value or "").lower().rstrip(".")
    return any(
        literal == suffix or literal.endswith("." + suffix) for suffix in suffixes
    )


# #35: the purpose groups a rule may target.  A document saved before the
# purpose groups existed does not define them, so a personal row that points at
# one has to degrade to PROXY instead of producing a dangling target.
PURPOSE_GROUPS = ("AI", "STREAMING", "SOCIAL", "DEV", "GAME")


def _group_names(document: dict[str, Any]) -> set[str]:
    return {
        str(group.get("name"))
        for group in document.get("groups") or []
        if isinstance(group, dict) and group.get("name")
    }


def _group_target(target: Any, groups: set[str]) -> Any:
    if target in PURPOSE_GROUPS and target not in groups:
        return "PROXY"
    return target


def target_fallbacks_for(
    document: dict[str, Any], rules: Iterable[dict[str, Any]]
) -> list[dict[str, Any]]:
    """Warn about personal rows whose purpose group this policy does not ship.

    The generated artifact stays valid (the row degrades to PROXY), but the
    user should know the row only routes by purpose once the template that
    defines those groups is applied.
    """
    groups = _group_names(document)
    diagnostics: list[dict[str, Any]] = []
    for index, item in enumerate(list(rules), start=1):
        if not item.get("enabled", True) or not item.get("value"):
            continue
        target = item.get("target")
        if target not in PURPOSE_GROUPS or target in groups:
            continue
        value = str(item.get("value"))
        diagnostics.append(
            _diagnostic(
                "PERSONAL_TARGET_FALLBACK",
                f"第 {index} 行 {item.get('type')}:{value} 指向 {target} 组，"
                "当前策略没有这个组，生成时按 PROXY 处理"
                "（应用带用途分组的新模板后自动生效）",
                "warning",
            )
        )
    return diagnostics


def compose_personal(
    document: dict[str, Any], rules: Iterable[dict[str, Any]]
) -> dict[str, Any]:
    """Return a copy of ``document`` with the personal layer applied.

    ``rules`` is the whole table (enabled and disabled).  Disabled rows only
    remove their key from the document; enabled rows are also spliced in, in
    table order, right after the private-network preamble.
    """
    items = list(rules)
    keys = {_key(item) for item in items if item.get("value") not in (None, "")}
    groups = _group_names(document)

    suffixes = {
        normalize_value("domain_suffix", str(item.get("value") or ""))
        for item in items
        if item.get("enabled", True)
        and item.get("type") == "domain_suffix"
        and item.get("value")
    }

    kept: list[dict[str, Any]] = []
    for rule in document.get("ordered_rules") or []:
        if _key(rule) in keys:
            continue
        if (
            rule.get("type") in ("domain", "domain_suffix")
            and _covered_by_suffix(str(rule.get("value") or ""), suffixes)
        ):
            continue
        kept.append(dict(rule))

    anchor = 0
    while anchor < len(kept) and _is_local_rule(kept[anchor]):
        anchor += 1

    present = {_key(rule) for rule in kept}
    extras: list[dict[str, Any]] = []
    for item in items:
        if not item.get("enabled", True):
            continue
        if not item.get("value"):
            continue
        key = _key(item)
        if key in present:
            continue
        present.add(key)
        extras.append(
            {
                "type": item["type"],
                "value": item["value"],
                "target": _group_target(item["target"], groups),
            }
        )

    kept[anchor:anchor] = extras
    composed = dict(document)
    composed["ordered_rules"] = kept
    return composed


def _diagnostic(code: str, message: str, severity: str) -> dict[str, Any]:
    return {"code": code, "message": message, "severity": severity}


# Diagnostic.message is bounded at 256 characters by the contract, so the
# shadow wording clips values and targets (long values are legal up to 1024).
_MESSAGE_BUDGET = 256
_VALUE_CLIPS = (64, 48, 32, 24, 16, 8, 4)


def _clip(value: Any, limit: int) -> str:
    text = str(value if value is not None else "")
    if len(text) <= limit:
        return text
    return text[: max(limit - 1, 0)] + "…"


def _source(rule: dict[str, Any]) -> str:
    return str(rule.get("source") or "user")


def _shadow_covers(wider: dict[str, Any], narrow: dict[str, Any]) -> bool:
    """True when every host ``wider`` matches is also matched by it before
    ``narrow`` would be reached — i.e. ``wider``'s match set contains
    ``narrow``'s.

    Only ``domain_suffix`` and ``domain_keyword`` can contain another rule:
    a ``domain`` literal matches exactly one host, so the only containment it
    could express is equality, which is the same key and therefore already
    handled by the duplicate/conflict pass.
    """
    wide_type = str(wider.get("type") or "")
    narrow_type = str(narrow.get("type") or "")
    wide = normalize_value(wide_type, str(wider.get("value") or ""))
    narrow = normalize_value(narrow_type, str(narrow.get("value") or ""))
    if not wide or not narrow:
        return False
    if wide_type == "domain_suffix":
        if narrow_type not in ("domain", "domain_suffix"):
            return False
        if narrow_type == "domain_suffix" and wide == narrow:
            # Same key: reported as DUPLICATE/CONFLICT, never as shadowing.
            return False
        # Mihomo's DOMAIN-SUFFIX matches the bare apex too, so an equal
        # value across two types *is* containment (the #33 gap).
        return _suffix_shadows(wide, narrow, narrow_type)
    if wide_type == "domain_keyword":
        if wide.startswith("."):
            # A leading dot never matches the bare apex, so such a keyword
            # cannot cover a whole suffix set or an apex literal.
            return False
        if narrow_type in ("domain", "domain_suffix"):
            # Every host containing ``narrow`` also contains ``wide``.
            return wide in narrow
        if narrow_type == "domain_keyword":
            return wide != narrow and wide in narrow
    return False


def _shadow_text(
    wider: dict[str, Any],
    wider_at: int,
    narrow: dict[str, Any],
    narrow_at: int,
    limit: int,
) -> str:
    return (
        f"personal 块第 {wider_at} 条 {wider.get('type')} "
        f"{_clip(wider.get('value'), limit)}"
        f"（target={_clip(wider.get('target'), 12)}，source={_source(wider)}）"
        f"在生成顺序里排在 personal 块第 {narrow_at} 条 {narrow.get('type')} "
        f"{_clip(narrow.get('value'), limit)}"
        f"（target={_clip(narrow.get('target'), 12)}，source={_source(narrow)}）"
        f"之前，匹配集合完全包含后者、目标不同"
        f"（{_clip(wider.get('target'), 12)} / {_clip(narrow.get('target'), 12)}），"
        f"后者永远不会命中。"
    )


def _shadow_message(
    wider: dict[str, Any], wider_at: int, narrow: dict[str, Any], narrow_at: int
) -> str:
    for limit in _VALUE_CLIPS:
        text = _shadow_text(wider, wider_at, narrow, narrow_at, limit)
        if len(text) <= _MESSAGE_BUDGET:
            return text
    return text[:_MESSAGE_BUDGET]


def _rendered_rows(items: Iterable[dict[str, Any]]) -> list[dict[str, Any]]:
    """Enabled, valued, key-deduplicated rows in table order — the rows the
    generated artifact actually renders.  The 1-based position in this list is
    the ordinal the shadow banners (panel and generation page alike) quote,
    so both pages name the same row with the same number."""
    rendered: list[dict[str, Any]] = []
    rendered_keys: set[tuple[str, str]] = set()
    for item in items:
        if not item.get("enabled", True):
            continue
        if not str(item.get("value") or "").strip():
            continue
        key = _key(item)
        if key in rendered_keys:
            continue
        rendered_keys.add(key)
        rendered.append(item)
    return rendered


def conflicts_for(
    document: dict[str, Any], items: Iterable[dict[str, Any]]
) -> list[dict[str, Any]]:
    """Conflicts among enabled personal rules and against the document.

    Only enabled rules participate: a disabled row is not rendered, so it
    cannot conflict with anything in the generated artifact.
    """
    enabled = [item for item in items if item.get("enabled", True)]
    diagnostics: list[dict[str, Any]] = []

    groups: dict[tuple[str, str], list[dict[str, Any]]] = {}
    for item in enabled:
        groups.setdefault(_key(item), []).append(item)
    for (rule_type, value), group in groups.items():
        if len(group) < 2:
            continue
        targets = sorted({str(entry.get("target")) for entry in group})
        if len(targets) > 1:
            diagnostics.append(
                _diagnostic(
                    "PERSONAL_RULE_CONFLICT",
                    f"{rule_type} {value} 被重复定义并指向不同目标"
                    f"（{'、'.join(targets)}），请先消除冲突。",
                    "error",
                )
            )
        else:
            diagnostics.append(
                _diagnostic(
                    "PERSONAL_RULE_DUPLICATE",
                    f"{rule_type} {value} 重复 {len(group)} 次，目标相同，属于冗余。",
                    "warning",
                )
            )

    # Shadowing: the personal block is spliced in table order, so an earlier
    # enabled row wins over a later one whose match set it contains.  Only
    # enabled rows with a value are rendered; the ordinal below is the row's
    # 1-based position inside the personal block of the generated artifact.
    rendered = _rendered_rows(items)

    for position, rule in enumerate(rendered):
        for earlier_at in range(position):
            earlier = rendered[earlier_at]
            if str(earlier.get("target")) == str(rule.get("target")):
                continue
            if not _shadow_covers(earlier, rule):
                continue
            diagnostics.append(
                _diagnostic(
                    "PERSONAL_RULE_SHADOWED",
                    _shadow_message(earlier, earlier_at + 1, rule, position + 1),
                    "warning",
                )
            )
            break

    document_keys: dict[tuple[str, str], dict[str, Any]] = {}
    for rule in document.get("ordered_rules") or []:
        document_keys[_key(rule)] = rule
    for item in enabled:
        existing = document_keys.get(_key(item))
        if existing is None:
            continue
        if existing.get("target") != item.get("target"):
            diagnostics.append(
                _diagnostic(
                    "PERSONAL_RULE_OVERRIDES_POLICY",
                    f"个人例外 {item.get('type')} {item.get('value')} 会覆盖策略文档中的"
                    f"同名规则（{existing.get('target')} → {item.get('target')}）。",
                    "warning",
                )
            )
    return diagnostics


def has_blocking_conflict(diagnostics: Iterable[dict[str, Any]]) -> bool:
    return any(diagnostic.get("severity") == "error" for diagnostic in diagnostics)


# Actionable next step appended to the generation-page wording.  Nouns match
# the panel banner ("personal 块第 N 条"), so the two pages describe one
# shadow with one vocabulary.
_ADVICE_TABLE = "可在个人例外表停用前者，或把两行的目标改成一致，然后重新生成。"
_ADVICE_DOCUMENT = "可把个人例外的目标改成与前者一致，或删除该行，然后重新生成。"


def _locate_rendered(
    rendered: list[dict[str, Any]], rule: dict[str, Any]
) -> tuple[int | None, dict[str, Any] | None]:
    """Find ``rule`` (type/value) among the rendered personal rows.

    Returns ``(1-based position, full item)`` — the item carries ``source`` /
    ``note``, which composed ordered_rules rows do not.
    """
    key = _key(rule)
    for position, item in enumerate(rendered, 1):
        if _key(item) == key:
            return position, item
    return None, None


def generation_shadow_rewording(
    rules: list[dict[str, Any]], hit_index: int, items: list[dict[str, Any]]
) -> str | None:
    """Chinese wording for a generation-time ``RULE_SHADOWED`` diagnostic.

    ``rules`` is the composed ``ordered_rules`` (personal layer already
    spliced), ``hit_index`` the 0-based position of the shadowed row, and
    ``items`` the whole personal table.  When the shadowed row is an enabled
    personal row, name both participating rows — type, value, target, source
    and the personal-block ordinal — with the panel banner's nouns, plus an
    executable next step.  Returns ``None`` when the shadowed row is not a
    personal row (shadowing among document rows only): the English baseline
    applies there.
    """
    if hit_index < 0 or hit_index >= len(rules):
        return None
    narrow = rules[hit_index]
    narrow_type = str(narrow.get("type") or "")
    if narrow_type not in ("domain", "domain_suffix"):
        return None

    wider: dict[str, Any] | None = None
    wider_index = -1
    for earlier_at in range(hit_index):
        candidate = rules[earlier_at]
        if str(candidate.get("type")) != "domain_suffix":
            continue
        if _suffix_shadows(
            str(candidate.get("value") or ""),
            str(narrow.get("value") or ""),
            narrow_type,
        ):
            wider, wider_index = candidate, earlier_at
            break
    if wider is None:
        return None

    rendered = _rendered_rows(items)
    narrow_at, narrow_item = _locate_rendered(rendered, narrow)
    if narrow_at is None or narrow_item is None:
        return None
    wider_at, wider_item = _locate_rendered(rendered, wider)

    text = ""
    for limit in _VALUE_CLIPS:
        if wider_item is not None and wider_at is not None:
            # Same vocabulary as the panel banner, verbatim.
            text = _shadow_text(
                wider_item, wider_at, narrow_item, narrow_at, limit
            ) + _ADVICE_TABLE
        else:
            text = (
                f"策略文档第 {wider_index + 1} 条 {wider.get('type')} "
                f"{_clip(wider.get('value'), limit)}"
                f"（target={_clip(wider.get('target'), 12)}）"
                f"在生成顺序里排在 personal 块第 {narrow_at} 条 "
                f"{narrow_item.get('type')} {_clip(narrow_item.get('value'), limit)}"
                f"（target={_clip(narrow_item.get('target'), 12)}，"
                f"source={_source(narrow_item)}）之前，"
                f"匹配集合完全包含后者、目标不同"
                f"（{_clip(wider.get('target'), 12)} / "
                f"{_clip(narrow_item.get('target'), 12)}），"
                f"后者永远不会命中。{_ADVICE_DOCUMENT}"
            )
        if len(text) <= _MESSAGE_BUDGET:
            return text
    return text[:_MESSAGE_BUDGET]
