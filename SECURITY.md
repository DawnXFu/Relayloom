# Security Policy

## Scope

Relayloom is a local-first proxy configuration workbench. It manages subscription sources, rules, routing/DNS policies, and local configuration generation, and does not hijack system proxy, TUN, or DNS settings.

Security-sensitive areas include:
- Local subscription HTTP listener (`127.0.0.1` loopback binding, bearer token comparison, header handling)
- Subscription and rule-pack parsing (YAML, JSON, URI/Base64, file size/redirect guards)
- Local kernel execution and workspace SQLite storage

## Reporting a Vulnerability

If you discover a security vulnerability, please **do not** open a public GitHub Issue.

Instead, report it privately via GitHub Security Advisories (**Security → Advisories → Report a vulnerability**) with:
- A clear description of the issue and potential impact
- Minimal reproduction steps or proof of concept
- Affected version / commit hash

We will acknowledge receipt and coordinate a fix before public disclosure.
