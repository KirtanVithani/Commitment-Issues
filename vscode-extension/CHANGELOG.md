# Changelog

All notable changes to the Commitment Issues VS Code extension are documented here.

## Unreleased

- Any provider listed by `ci ai` can be used, and the saved choice is the default.

## [0.1.0] — 2026-12-02

First public release.

### Added

- **CI: Resolve Conflict in Current File** — analyzes the open conflicted file
  through the local analysis server and proposes an AST-aware resolution.
- **CI: Preview Merge Risk for Branch** — compares two refs through the server
  and reports the merge risk summary.
- **CI: Restart Analysis Server** — restarts the background `ci serve` process.
- Side-by-side diff preview for resolutions below the verification threshold.
- Automatic conflict detection when a file with conflict markers is opened.
- Settings for binary path, provider (`ollama`, `gemini`, `groq`), model,
  minimum verification score, server port, and auto-detection.

### Security

- The analysis server is started on `127.0.0.1` only and never exposed to the
  network.
- Applying a resolution is always confirmed, and reloading the editor warns
  before discarding unsaved edits.
