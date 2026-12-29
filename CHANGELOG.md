# Changelog

All notable changes to Relayloom will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.2] - 2026-12-29

### Added
- **Unified cross-platform gaming preset**: Built-in remote, Geo, and offline standard rule packs now include two shared gaming categories (`游戏下载 CDN` and `游戏平台`, 20 entries per pack) instead of splitting platforms individually. Game download CDNs (including `egs-cloudfront-chunks.epicgamescdn.com` across generated Mihomo and sing-box configs for remote/Geo sources as well as the offline download pack) match first and default to `DIRECT`, while platform login/store/community traffic follows and defaults to the proxy fallback.
- **Routing policy preset action**: Added a "Gaming preset" action next to "Add category" in the routing policy editor (`overlay` and `local` modes). It reuses existing references without creating duplicate rows, preserves existing outbounds and manual rules, and promotes download-only rows ahead of gaming platform rows when needed.

### Changed
- **Dependencies & build stability**: Updated Wails v3 and `@wailsio/runtime` to `3.2.0` (#31, superseding #29), `antd` to `6.7.5` (#27, #30), `@tanstack/react-query` to `5.108.9` (#26), `golang.org/x/text` to `0.45.0` (#20), `typescript` to `7.1.2` (#25), `vite` to `8.4.6` with desktop quit dialog E2E stabilization (#28), and React type definitions (#22).

### Release notes
- Windows x64 single-file portable archive (`relayloom-v0.1.2-windows-x64.zip`, containing only `relayloom.exe` with embedded `LICENSE` and `THIRD_PARTY_LICENSES.md`). The binary is unsigned; Windows SmartScreen may warn on first launch.
- Release artifacts are assembled by `scripts/package-windows.ps1` from `VERSION` (`0.1.2`); `SHA256SUMS.txt` covers `relayloom.exe` and the portable archive.

## [0.1.1] - 2026-12-19

### Added
- **Single-NIC LAN subscription switcher & three-surface copy**: Turning on "Allow external device access" now auto-detects and ranks concrete local IPv4 network adapters (excluding local proxy TUN adapters such as `198.18.0.0/15`, `Meta`, `Mihomo`, `Clash`, `sing-tun`, `wintun`, while preserving physical LAN, Tailscale, and WireGuard adapters). Users can switch NICs and copy addresses directly in Settings (`http://<IP>:<port>`), Configuration Delivery/List (`[Local | LAN]` copy toggle + NIC switcher for full `/s/{token}` URLs), and the System Tray popover.
- **Zero-downtime NIC switching & companion loopback**: The delivery server now maintains independent loopback (`127.0.0.1`) and single-NIC external listeners (`scope: "interface"` in `gateway-local.json`, fail-closed on downgrade to `v0.1.0`), keeping local proxy clients connected when switching adapters, preserving the active adapter if a switch fails, and degrading cleanly to loopback if the external NIC disconnects.

### Fixed
- **Mihomo QUIC/UDP direct leak prevention**: Generated Mihomo configurations now enable domain sniffing (`sniffer` for HTTP, TLS, and QUIC with `force-dns-mapping` and `parse-pure-ip`) and default proxy `udp: true` when unspecified (matching sing-box TCP+UDP takeover while keeping explicit `udp: false` nodes guarded by `,REJECT` rules and UDP DNS checks). Bumped Mihomo compiler output version to `3` so previously cached Mihomo artifacts republish automatically, and stripped `sniffer` from throwaway loopback probe configs.

### Testing
- Extended the packaged desktop smoke test (`frontend/e2e/desktop-smoke.mjs`) and release policy documentation (`CONTRIBUTING.md`) to verify that settings and the `%LOCALAPPDATA%\Relayloom` workspace survive launching `relayloom.exe` from a relocated directory.

### Release notes
- Windows x64 single-file portable archive (`relayloom-v0.1.1-windows-x64.zip`, containing only `relayloom.exe` with embedded `LICENSE` and `THIRD_PARTY_LICENSES.md`). The binary is unsigned; Windows SmartScreen may warn on first launch.
- Release artifacts are assembled by `scripts/package-windows.ps1` from `VERSION` (`0.1.1`); `SHA256SUMS.txt` covers `relayloom.exe` and the portable archive.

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
