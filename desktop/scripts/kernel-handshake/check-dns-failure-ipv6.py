#!/usr/bin/env python3
"""Prove the DNS-failure and IPv6 halves of the three-state policy (#34 AC4/AC5).

The shipped policy ends in ``MATCH,REJECT`` and relies on DNS for its last
decision: once no domain rule matches, the ``cn-ip`` rule resolves the target
and only a Chinese answer may go DIRECT. That makes "the resolver failed" a
real routing state, and it must be visibly different from "the resolver
answered, the answer is foreign, so REJECT".

This check generates the *shipped* policy through the backend app, points every
DNS pool at a controlled UDP upstream on loopback, and then drives one real
mihomo kernel. The upstream is the only moving part: it serves three distinct
failure modes plus a success case, keyed by the query suffix:

  ``*.nxd.pv.invalid``   -> NXDOMAIN (rcode 3)
  ``*.sfail.pv.invalid`` -> SERVFAIL (rcode 2)
  ``*.to.pv.invalid``    -> no reply at all (resolver timeout)
  ``*.ok.pv.invalid``    -> A/AAAA answer 198.51.100.9 / 2001:db8::9
  ``*.multi.pv.invalid`` -> two A records: 223.5.5.5 (CN) and 198.51.100.9

Each host is sent through SOCKS5 UDP ASSOCIATE (so the kernel's routing path,
not just its resolver, is observed) and the kernel is also queried as a DNS
server so the client-visible rcode is recorded. IPv6 literals are probed in the
same run: an unknown documentation address must hit ``MATCH,REJECT`` while
link-local and ULA addresses must hit the ``IP-CIDR6`` DIRECT rules. The
``multi`` hosts show that a mixed CN/foreign answer set is judged by the one
address the resolver happened to return, not by the whole set.

The two failure classes are separated by one log line:

  * resolver failed   -> ``[DNS] resolve <host> error: couldn't find ip``
                         followed by ``match Match using REJECT``
  * resolved + foreign -> no ``resolve ... error`` line; instead
                         ``[DNS] <host> --> <ip>`` then ``match Match using REJECT``

Every socket is bound to 127.0.0.1, every proxy node points at a dead loopback
port and every destination is a documentation address or a controlled loopback
upstream. The one exception is the ``multi`` control address 223.5.5.5, which is
a real CN address by construction (the ``cn-ip`` rule only contains real
addresses); it receives a few UDP datagrams that no service answers, exactly as
the ``223.5.5.5:53`` control in ``check-udp-leak.py`` does. No credentials are
written to the report.

Usage:
  uv run --project backend python desktop/scripts/kernel-handshake/check-dns-failure-ipv6.py
"""
from __future__ import annotations

import argparse
import hashlib
import importlib.util
import json
import re
import socket
import struct
import subprocess
import sys
import tempfile
import threading
import time
import urllib.request
from datetime import datetime, timedelta, timezone
from pathlib import Path

REPO = Path(__file__).resolve().parents[3]
HERE = Path(__file__).resolve().parent
sys.path[:0] = [
    str(REPO / "backend" / "src"),
    str(REPO / "backend" / "tests"),
    str(HERE),
]

import yaml  # noqa: E402

from kernel import find_kernel, free_port, kernel_version  # noqa: E402


def _load_udp_leak():
    """Load the sibling probe for its shipped-config builder and SOCKS5 helper."""
    path = HERE / "check-udp-leak.py"
    spec = importlib.util.spec_from_file_location("check_udp_leak", path)
    module = importlib.util.module_from_spec(spec)
    sys.modules["check_udp_leak"] = module
    spec.loader.exec_module(module)
    return module


udp_leak = _load_udp_leak()

CST = timezone(timedelta(hours=8))
# A domain whose answer set mixes a Chinese address with a foreign one: the
# cn-ip rule can only look at the single address the resolver hands it.
MULTI_SUFFIX = "multi.pv"
MULTI_A = ("223.5.5.5", "198.51.100.9")
MULTI_HOSTS = [f"m{i}.{MULTI_SUFFIX}.invalid" for i in range(1, 5)]
MODES = {
    "nxd.pv": 3,      # NXDOMAIN
    "sfail.pv": 2,    # SERVFAIL
    "to.pv": None,    # never answer: the kernel's own resolver timeout
    "ok.pv": 0,       # success
    MULTI_SUFFIX: 0,  # two A records, one Chinese and one foreign
}
A_ANSWER = "198.51.100.9"
AAAA_ANSWER = "2001:db8::9"


def sha256_text(text: str) -> str:
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


def classify(name: str) -> tuple[str, int | None]:
    for suffix, rcode in MODES.items():
        if f".{suffix}." in name:
            return suffix, rcode
    return "other", 0


def question_end(data: bytes) -> int:
    j = 12
    while j < len(data) and data[j]:
        j += 1 + data[j]
    return j + 5  # zero label + qtype(2) + qclass(2)


class ControlledUpstream:
    """UDP DNS server whose answer depends on the query suffix."""

    def __init__(self) -> None:
        self.sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        self.sock.bind(("127.0.0.1", 0))
        self.port = self.sock.getsockname()[1]
        self.queries: list[dict] = []
        self._stop = threading.Event()
        self.thread = threading.Thread(target=self._serve, daemon=True)
        self.thread.start()

    def _serve(self) -> None:
        while not self._stop.is_set():
            try:
                data, addr = self.sock.recvfrom(4096)
            except OSError:
                return
            try:
                self._answer(data, addr)
            except Exception as exc:  # noqa: BLE001 - recorded, never hidden
                self.queries.append({"error": repr(exc)})

    def _answer(self, data: bytes, addr) -> None:
        name = ""
        parts: list[str] = []
        i = 12
        while i < len(data) and data[i]:
            ln = data[i]
            parts.append(data[i + 1:i + 1 + ln].decode())
            i += 1 + ln
        name = ".".join(parts)
        qend = question_end(data)
        qtype = struct.unpack(">H", data[i + 1:i + 3])[0] if i + 3 <= len(data) else 0
        suffix, rcode = classify(name)
        self.queries.append({"name": name, "qtype": qtype, "mode": suffix, "rcode": rcode})
        if rcode is None:  # black hole: no reply, resolver times out
            return
        resp = bytearray(data[:2])
        resp += struct.pack(">H", 0x8180 | rcode)
        # header: id(2) flags(2) qdcount(2) ancount(2) nscount(2) arcount(2)
        resp += struct.pack(">HHHH", 1, 0, 0, 0)
        resp += data[12:qend]  # echo the question verbatim
        if rcode == 0 and suffix == MULTI_SUFFIX and qtype == 1:
            for ip in MULTI_A:
                resp += struct.pack(">HHHIH", 0xC00C, 1, 1, 60, 4)
                resp += socket.inet_aton(ip)
            resp[6:8] = struct.pack(">H", len(MULTI_A))  # ancount
        elif rcode == 0:
            if qtype == 28:
                resp += struct.pack(">HHHIH", 0xC00C, 28, 1, 60, 16)
                resp += socket.inet_pton(socket.AF_INET6, AAAA_ANSWER)
            else:
                # Name / Type / Class / TTL / RDLENGTH — RDLENGTH is required or
                # the kernel drops the answer.
                resp += struct.pack(">HHHIH", 0xC00C, 1, 1, 60, 4)
                resp += socket.inet_aton(A_ANSWER)
            resp[6:8] = struct.pack(">H", 1)  # ancount
        self.sock.sendto(bytes(resp), addr)

    def summary(self) -> dict:
        counts: dict[str, dict[str, int]] = {}
        for q in self.queries:
            if "error" in q:
                counts.setdefault("error", {"count": 0})
                counts["error"]["count"] += 1
                continue
            bucket = counts.setdefault(q["mode"], {"count": 0, "qtype": {}})
            bucket["count"] += 1
            key = str(q["qtype"])
            bucket["qtype"][key] = bucket["qtype"].get(key, 0) + 1
        return {"port": self.port, "answer": {"A": A_ANSWER, "AAAA": AAAA_ANSWER},
                "counts": counts}

    def close(self) -> None:
        self._stop.set()
        try:
            self.sock.close()
        except OSError:
            pass


def prepare_config(config_text: str, work: Path, dns_port: int) -> tuple[Path, int, int]:
    """Rewrite only the ports, DNS upstream and node address of the shipped YAML."""
    doc = yaml.safe_load(config_text)
    mixed = free_port()
    controller_port = free_port()
    dns_listen_port = free_port()
    doc["mixed-port"] = mixed
    doc["external-controller"] = f"127.0.0.1:{controller_port}"
    doc["secret"] = ""
    doc["log-level"] = "debug"
    doc["dns"]["listen"] = f"127.0.0.1:{dns_listen_port}"
    upstream = f"udp://127.0.0.1:{dns_port}"
    doc["dns"]["nameserver"] = [upstream]
    doc["dns"]["proxy-server-nameserver"] = [upstream]
    doc["dns"]["direct-nameserver"] = [upstream]
    # default-nameserver stays a real resolver: it bootstraps DoH hostnames and
    # is not consulted for the loopback IP upstream used here.
    dead_port = free_port()
    for proxy in doc["proxies"]:
        proxy["server"] = "127.0.0.1"
        proxy["port"] = dead_port
        proxy["udp"] = True

    work.mkdir(parents=True, exist_ok=True)
    home = work / "home"
    (home / "providers").mkdir(parents=True, exist_ok=True)
    generated = yaml.safe_load(config_text)
    for pid, spec in generated.get("rule-providers", {}).items():
        if spec.get("type") != "http":
            continue
        name = udp_leak.provider_file_name(pid, spec["url"])
        payload, _origin = udp_leak.fetch_provider(spec["url"], name)
        (home / "providers" / name).write_bytes(payload)
        target = doc["rule-providers"][pid]
        target.pop("proxy", None)
        target.pop("interval", None)
        target["type"] = "file"
        target["path"] = str(home / "providers" / name)
    config_path = work / "config.yaml"
    config_path.write_text(yaml.safe_dump(doc, allow_unicode=True, sort_keys=False), encoding="utf-8")
    return config_path, mixed, dns_listen_port


def kernel_dns_query(port: int, qname: str, qtype: int, wait: float) -> dict:
    q = struct.pack(">HHHHHH", 0x1234, 0x0100, 1, 0, 0, 0)
    for part in qname.rstrip(".").split("."):
        q += bytes([len(part)]) + part.encode()
    q += b"\x00" + struct.pack(">HH", qtype, 1)
    sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    sock.settimeout(wait)
    try:
        sock.sendto(q, ("127.0.0.1", port))
        data, _ = sock.recvfrom(4096)
        out = {"rcode": data[3] & 0x0F, "answers": struct.unpack(">H", data[6:8])[0]}
        if qtype == 1 and out["answers"] and len(data) >= 4:
            # The answer to an A query under fake-ip, not an upstream address.
            out["a"] = socket.inet_ntoa(data[-4:])
        return out
    except socket.timeout:
        return {"timeout": True}
    finally:
        sock.close()


def run_probe(config_text: str, work: Path, dns_port: int) -> dict:
    config_path, mixed, dns_listen_port = prepare_config(config_text, work, dns_port)
    controller_port = int(
        yaml.safe_load(config_path.read_text(encoding="utf-8"))["external-controller"]
        .rsplit(":", 1)[1]
    )
    log_path = work / "kernel.log"
    proc = subprocess.Popen(
        [KERNEL, "-d", str(work / "home"), "-f", str(config_path)],
        stdout=open(log_path, "w", encoding="utf-8"),
        stderr=subprocess.STDOUT,
    )
    try:
        ready = False
        for _ in range(200):
            try:
                with urllib.request.urlopen(
                    f"http://127.0.0.1:{controller_port}/version", timeout=1
                ) as resp:
                    ready = resp.status == 200
            except Exception:
                ready = False
            if ready:
                break
            time.sleep(0.1)
        assert ready, "kernel did not become ready"
        time.sleep(0.5)
        routing = {}
        # Each datagram is addressed by domain, so the kernel must resolve it
        # before the cn-ip rule can decide. The reply window is the real
        # connection result; REJECT and resolver failure both end in silence.
        routing["nxdomain"] = udp_leak.socks5_udp(
            mixed, 0x03, b"host1.nxd.pv.invalid", 443, b"\x00" * 8, wait=6
        )
        routing["servfail"] = udp_leak.socks5_udp(
            mixed, 0x03, b"host2.sfail.pv.invalid", 443, b"\x00" * 8, wait=6
        )
        routing["timeout"] = udp_leak.socks5_udp(
            mixed, 0x03, b"host3.to.pv.invalid", 443, b"\x00" * 8, wait=9
        )
        routing["resolved-reject-control"] = udp_leak.socks5_udp(
            mixed, 0x03, b"host4.ok.pv.invalid", 443, b"\x00" * 8, wait=6
        )
        routing["ipv6-unknown"] = udp_leak.socks5_udp(
            mixed, 0x04, socket.inet_pton(socket.AF_INET6, "2001:db8::1"), 9999, b"\x00" * 8, wait=5
        )
        routing["ipv6-linklocal"] = udp_leak.socks5_udp(
            mixed, 0x04, socket.inet_pton(socket.AF_INET6, "fe80::1"), 9999, b"\x00" * 8, wait=5
        )
        routing["ipv6-ula"] = udp_leak.socks5_udp(
            mixed, 0x04, socket.inet_pton(socket.AF_INET6, "fc00::1"), 9999, b"\x00" * 8, wait=5
        )
        # A domain with one Chinese and one foreign address: the cn-ip rule sees
        # exactly one of them, so the verdict follows whichever the resolver
        # picked. Four distinct names keep the DNS cache out of the measurement.
        for host in MULTI_HOSTS:
            routing[f"multi:{host}"] = udp_leak.socks5_udp(
                mixed, 0x03, host.encode(), 443, b"\x00" * 8, wait=4
            )
        # Ask the kernel itself as a DNS client. Under fake-ip these queries are
        # answered locally without consulting the upstream, which is itself the
        # observation recorded for the boundary report.
        dns_client = {}
        for label, qname, qtype in [
            ("nxdomain-a", "host1.nxd.pv.invalid", 1),
            ("nxdomain-aaaa", "host1.nxd.pv.invalid", 28),
            ("servfail-a", "host2.sfail.pv.invalid", 1),
            ("timeout-a", "host3.to.pv.invalid", 1),
            ("resolved-a", "host4.ok.pv.invalid", 1),
        ]:
            dns_client[label] = kernel_dns_query(dns_listen_port, qname, qtype, 9)
        time.sleep(1.5)
    finally:
        proc.terminate()
        try:
            proc.wait(timeout=10)
        except subprocess.TimeoutExpired:
            proc.kill()
    log = log_path.read_text(encoding="utf-8", errors="replace")
    lines = [
        re.sub(r'time="[^"]*" ', "", line)
        for line in log.splitlines()
        if "[DNS]" in line or "[UDP]" in line
    ]
    multi = {}
    for host in MULTI_HOSTS:
        multi[host] = {
            "probe": routing[f"multi:{host}"],
            "chosen_ip": _chosen_ip(lines, host),
            "match_line": _find(lines, f"--> {host}:443", "match "),
        }
    return {
        "config_sha256": sha256_text(config_path.read_text(encoding="utf-8")),
        "routing": routing,
        "fake_ip_queries": dns_client,
        "multi_answer": multi,
        "kernel_log_lines": lines,
    }


def _find(lines: list[str], *needles: str) -> str | None:
    for line in lines:
        if all(n in line for n in needles):
            return line
    return None


def _chosen_ip(lines: list[str], host: str) -> str | None:
    """The single address the resolver handed the router for ``host``."""
    pattern = re.compile(rf'\[DNS\] {re.escape(host)} --> (?P<ip>[0-9a-fA-F:.]+)"$')
    for line in lines:
        match = pattern.search(line)
        if match:
            return match.group("ip")
    return None


def main() -> int:
    global KERNEL
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--kernel", default=None, help="path to a mihomo binary (default: autodetect)")
    parser.add_argument(
        "--json",
        default=str(REPO / "desktop" / "evidence" / "dns-failure-ipv6.json"),
        help="evidence file to write",
    )
    args = parser.parse_args()
    KERNEL = args.kernel or find_kernel()
    if not KERNEL or not Path(KERNEL).is_file():
        print("no mihomo kernel found; pass --kernel or set PC_MIHOMO", file=sys.stderr)
        return 2

    work = Path(tempfile.mkdtemp(prefix="pc-dns-failure-"))
    config_text = udp_leak.build_config(work / "runtime")
    generated = yaml.safe_load(config_text)
    upstream = ControlledUpstream()
    try:
        run = run_probe(config_text, work / "run", upstream.port)
    finally:
        upstream.close()

    report: dict = {
        "generated_at": datetime.now(CST).isoformat(timespec="seconds"),
        "kernel": {
            "path": Path(KERNEL).name,
            "version": kernel_version(KERNEL),
            "sha256": hashlib.sha256(Path(KERNEL).read_bytes()).hexdigest(),
        },
        "generated_config": {
            "sha256": sha256_text(config_text),
            "final_rule": generated["rules"][-1],
            "enhanced_mode": generated["dns"].get("enhanced-mode"),
            "ipv6": generated["dns"].get("ipv6"),
            "nameserver_policy_entries": len(generated["dns"].get("nameserver-policy") or {}),
        },
        "upstream": upstream.summary(),
        "distinction": {
            "resolver_failure": "[DNS] resolve <host> error: couldn't find ip",
            "resolved_then_rejected": "[DNS] <host> --> <ip> (no 'resolve ... error' line)",
            "rule": "the presence of a line matching '[DNS] resolve .* error:' separates a "
                    "resolver failure from a successful resolution; both end in "
                    "'match Match using REJECT'",
            "within_failures": "NXDOMAIN, SERVFAIL and timeout produce the same resolve-error "
                               "line; which one happened is only visible at the controlled "
                               "upstream (rcode 3 / rcode 2 / no reply), not in the routing log",
        },
        "runs": [run],
        "checks": [],
    }
    failures: list[str] = []

    def record(cid: str, ok: bool, detail, evidence: str | None = None) -> None:
        entry = {"id": cid, "ok": ok, "detail": detail}
        if evidence is not None:
            entry["evidence_line"] = evidence
        report["checks"].append(entry)
        if not ok:
            failures.append(cid)
        print(f"[{'ok' if ok else 'FAIL'}] {cid}: {detail}")

    lines = run["kernel_log_lines"]
    routing = run["routing"]
    fake_ip = run["fake_ip_queries"]

    def failure_case(cid: str, probe_key: str, host: str) -> None:
        match = _find(lines, f"--> {host}:443", "using REJECT")
        resolve_error = _find(lines, f"[DNS] resolve {host}", "error:")
        ok = bool(match) and bool(resolve_error) and routing[probe_key]["reply_bytes"] == 0
        record(
            cid,
            ok,
            {
                "probe": routing[probe_key],
                "match_line": match,
                "resolve_error_line": resolve_error,
            },
            resolve_error,
        )

    failure_case("nxdomain-lands-on-reject", "nxdomain", "host1.nxd.pv.invalid")
    failure_case("servfail-lands-on-reject", "servfail", "host2.sfail.pv.invalid")
    failure_case("timeout-lands-on-reject", "timeout", "host3.to.pv.invalid")

    control_host = "host4.ok.pv.invalid"
    control_match = _find(lines, f"--> {control_host}:443", "using REJECT")
    control_answer = _find(lines, "[DNS]", f"{control_host} --> {A_ANSWER}")
    control_error = _find(lines, f"[DNS] resolve {control_host}", "error:")
    record(
        "resolved-then-reject-control",
        bool(control_match)
        and bool(control_answer)
        and control_error is None
        and routing["resolved-reject-control"]["reply_bytes"] == 0,
        {
            "probe": routing["resolved-reject-control"],
            "match_line": control_match,
            "answer_line": control_answer,
            "resolve_error_line": control_error,
        },
        control_answer,
    )

    # The whole point of the evidence: the SAME reject landing is reached by a
    # resolver failure and by a successful-but-foreign answer, and only the
    # 'resolve ... error' line tells them apart.
    failure_errors = sum(
        1 for host in ("host1.nxd.pv.invalid", "host2.sfail.pv.invalid", "host3.to.pv.invalid")
        if _find(lines, f"[DNS] resolve {host}", "error:")
    )
    record(
        "failure-vs-resolution-distinguished",
        failure_errors == 3 and control_error is None and bool(control_answer),
        "three failures carry '[DNS] resolve ... error: couldn't find ip'; the "
        f"successful resolution carries '[DNS] {control_host} --> {A_ANSWER}' and no error line",
        _find(lines, f"[DNS] resolve {control_host}", "error:") or control_answer,
    )

    # Supporting observation for the boundary report: the shipped DNS section
    # is fake-ip, so a client query is answered locally and never reaches the
    # (controlled) upstream — the routing probes above are what force a real
    # resolution via the cn-ip rule.
    a_queries = [v for k, v in fake_ip.items() if k.endswith("-a")]
    fake_ok = (
        len(fake_ip) == 5
        and all(v.get("rcode") == 0 for v in fake_ip.values())
        and all(v.get("a", "").startswith("198.18.") for v in a_queries)
    )
    record("fake-ip-answers-at-query-time", fake_ok, fake_ip)

    ipv6_unknown = _find(lines, "[2001:db8::1]:9999", "using REJECT")
    record(
        "ipv6-unknown-lands-on-reject",
        bool(ipv6_unknown) and routing["ipv6-unknown"]["reply_bytes"] == 0,
        {"probe": routing["ipv6-unknown"], "line": ipv6_unknown},
        ipv6_unknown,
    )
    ipv6_link = _find(lines, "[fe80::1]:9999", "match IPCIDR(fe80::/10)", "using DIRECT")
    record(
        "ipv6-linklocal-lands-direct",
        bool(ipv6_link),
        {"probe": routing["ipv6-linklocal"], "line": ipv6_link},
        ipv6_link,
    )
    ipv6_ula = _find(lines, "[fc00::1]:9999", "match IPCIDR(fc00::/7)", "using DIRECT")
    record(
        "ipv6-ula-lands-direct",
        bool(ipv6_ula),
        {"probe": routing["ipv6-ula"], "line": ipv6_ula},
        ipv6_ula,
    )

    # Boundary observation: with two A records the router only ever sees one of
    # them, so a mixed CN/foreign answer set lands on DIRECT or REJECT depending
    # on which address the resolver handed over — the same domain is not stable.
    multi = run["multi_answer"]
    resolved = [v for v in multi.values() if v["chosen_ip"] in MULTI_A]
    consistent = all(
        (v["chosen_ip"] == MULTI_A[0] and "using DIRECT" in (v["match_line"] or ""))
        or (v["chosen_ip"] == MULTI_A[1] and "using REJECT" in (v["match_line"] or ""))
        for v in resolved
    )
    record(
        "mixed-answer-decided-by-one-ip",
        len(resolved) == len(MULTI_HOSTS) and consistent,
        {
            "answer_set": list(MULTI_A),
            "chosen": {host: v["chosen_ip"] for host, v in multi.items()},
            "note": "the cn-ip rule judges the single resolved address; a set with "
                    "both a CN and a foreign address therefore flips verdict per resolution",
        },
    )

    report["ok"] = not failures
    report["failures"] = failures
    out = Path(args.json)
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print(f"evidence written to {out}")
    return 0 if not failures else 1


if __name__ == "__main__":
    raise SystemExit(main())
