# Security Policy

## Supported Versions

Security fixes are applied to the active `main` branch and latest release builds.

## Reporting a Vulnerability

Please **do not** open a public GitHub issue for security vulnerabilities (such as path traversal, arbitrary file writes, command injection, or credential leakage).

Instead, report vulnerabilities privately through GitHub Security Advisories on `devlup-labs/Commitment-Issues` or by contacting the repository maintainers directly. Include:

- A description of the issue and affected component (`backend`, `frontend`, `vscode-extension`, or CI action)
- Steps to reproduce or a minimal proof of concept
- Potential impact

## Security Model Notes

- `ci serve` binds to `127.0.0.1` by default and accepts requests only from loopback browser origins. It is designed as a local developer companion tool rather than a multi-tenant internet-facing service.
- AI provider keys (`AI_API_KEY`) are read from environment variables and redacted from logs and error payloads.
