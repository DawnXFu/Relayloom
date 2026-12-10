# Changelog

All notable changes to Relayloom will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.0] - 2026-12-10

First release.

### Added
- Local-first proxy configuration workbench for Windows x64 (sources, nodes, configurations, proxy groups, rule sets, routing policies, DNS policies, and multi-format artifact generation).
- Target format compilers for Mihomo YAML, sing-box JSON, and URI / Base64 subscriptions.
- Local loopback subscription delivery server with bearer token authentication.
- Optional on-demand connectivity probing with user-managed external kernels (sing-box, Mihomo, Xray-core).
- Bilingual Chinese / English UI, system tray support, `--tray` silent tray startup flag, automatic Start Menu shortcut with path self-healing, opt-in Windows startup toggle and one-click in-app uninstall, single-instance guard, embedded licenses, and embedded Windows PE version metadata & application manifest.
- Automated single-file Windows portable ZIP packaging with GitHub Release workflow.

### Release notes
- Windows x64 single-file portable archive (`relayloom-v0.1.0-windows-x64.zip`, containing only `relayloom.exe` with embedded `LICENSE` and `THIRD_PARTY_LICENSES.md`). The binary is unsigned; Windows SmartScreen may warn on first launch.
- Release artifacts are assembled by `scripts/package-windows.ps1` from the committed `VERSION` (currently `0.1.0`); `SHA256SUMS.txt` covers `relayloom.exe` and the portable archive.
