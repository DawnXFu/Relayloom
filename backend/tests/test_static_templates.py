"""The desktop ships the current templates and validates literal rule input."""
import json

import pytest

from conftest import REPO_ROOT
from test_policy import validate_doc

TEMPLATES = REPO_ROOT / "desktop/src/features/policy/templates"


def test_only_current_template_assets_are_present():
    assert {p.name for p in TEMPLATES.glob("*.json")} == {"geo-split.json", "personal.json"}
    assert not (REPO_ROOT / "desktop/assets/rules/ACL4SSR/Clash/ChinaIp.list").exists()


@pytest.mark.parametrize('kind,value', [('domain_keyword', 'foo,REJECT'),
                                      ('process_name', 'foo\nMATCH'),
                                      ('process_name', 'C:\\bad.exe')])
def test_new_literal_rule_types_reject_injection(session, kind, value):
    client, csrf = session
    doc = json.loads((TEMPLATES / 'geo-split.json').read_text('utf-8'))
    doc['ordered_rules'].insert(0, {'type': kind, 'value': value, 'target': 'PROXY'})
    report = validate_doc(client, csrf, doc).json()['data']
    assert not report['valid']
    assert any(d['code'] == 'RULE_VALUE_INVALID' for d in report['diagnostics'])
