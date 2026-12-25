# Security Policy

## Supported Versions

Security fixes are applied to the active `main` branch and latest release builds.

## Reporting a Vulnerability

Please **do not** open a public GitHub issue for security vulnerabilities (such as path traversal, arbitrary file writes, command injection, or credential leakage).

Instead, report vulnerabilities privately through GitHub Security Advisories on `KirtanVithani/Commitment-Issues` or by contacting the repository maintainers directly. Include:

- A description of the issue and affected component (`backend`, `frontend`, `vscode-extension`, or CI action)
- Steps to reproduce or a minimal proof of concept
- Potential impact

## Security Model Notes

- `ci serve` binds to `127.0.0.1` by default and accepts requests only from loopback browser origins. It is designed as a local developer companion tool rather than a multi-tenant internet-facing service.
- API keys come from `AI_API_KEY` or from the settings file that the web app and `ci ai use` write. That file is plain text, readable only by your user account (mode 0600). Keys are never returned by the API and are redacted from logs and errors.
- A saved key is dropped when the provider or server address changes, so it is never sent to a different server.
- With a hosted provider, the conflicting code and its surrounding context are sent to that provider. With a local provider they stay on your machine.
