"""Synthetic test of identity ambiguity handling before persistence design freeze."""

from dataclasses import dataclass
import itertools
import unicodedata
import unittest


@dataclass(frozen=True)
class Record:
    source: str
    entry: str
    name: str
    parameters: str


def keys(record):
    return (
        (record.source, "connection", record.parameters),
        (record.source, "name", unicodedata.normalize("NFC", record.name)),
    )


def reconcile(records, existing):
    """Return components and conflicting anchors from one complete effective snapshot."""
    groups = {}
    for index, record in enumerate(records):
        for key in keys(record):
            groups.setdefault(key, []).append(index)
    seen = set()
    resolved_keys = set()
    result = set()
    for start in range(len(records)):
        if start in seen:
            continue
        queue = [start]
        component = set()
        anchors = set()
        while queue:
            index = queue.pop()
            if index in seen:
                continue
            seen.add(index)
            record = records[index]
            component.add(record)
            for key in keys(record):
                if key in resolved_keys:
                    continue
                resolved_keys.add(key)
                anchors.update(existing.get(key, ()))
                queue.extend(groups[key])
        result.add((frozenset(component), frozenset(anchors)))
    return result


class IdentityFixture(unittest.TestCase):
    def test_rename_and_entry_removal_keep_connection_anchor(self):
        old = Record("source", "entry-a", "old", "vless:a")
        current = Record("source", "entry-b", "new", "vless:a")
        saved = {keys(old)[0]: {"stable-node"}}
        self.assertEqual(reconcile([current], saved), {(frozenset([current]), frozenset(saved[keys(old)[0]]))})
        self.assertEqual(reconcile([], saved), set())
        self.assertEqual(reconcile([current], saved), {(frozenset([current]), frozenset({"stable-node"}))})

    def test_cross_source_records_keep_ownership(self):
        one = Record("one", "entry", "same", "ss:a")
        two = Record("two", "entry", "same", "ss:a")
        self.assertEqual(len(reconcile([one, two], {})), 2)

    def test_single_source_unicode_name_can_join_multiple_definitions(self):
        a = Record("source", "one", "Cafe\u0301", "vless:a")
        b = Record("source", "two", "Caf\u00e9", "ss:b")
        self.assertEqual(reconcile([a, b], {}), {(frozenset([a, b]), frozenset())})

    def test_transitive_bridge_never_selects_one_of_two_anchors(self):
        a = Record("source", "one", "alpha", "ss:a")
        b = Record("source", "two", "beta", "ss:b")
        bridge = Record("source", "three", "beta", "ss:a")
        saved = {keys(a)[0]: {"left"}, keys(b)[1]: {"right"}}
        expected = {(frozenset([a, b, bridge]), frozenset({"left", "right"}))}
        for order in itertools.permutations([a, b, bridge]):
            self.assertEqual(reconcile(order, saved), expected)


if __name__ == "__main__":
    unittest.main(verbosity=2)
