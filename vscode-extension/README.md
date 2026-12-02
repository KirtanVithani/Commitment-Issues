# Commitment Issues — VS Code Extension

AI-powered Git merge conflict resolution using AST-aware semantic analysis.

**Local-first:** works with Ollama (default, free), Gemini, or Groq. No data leaves your machine when using Ollama.

## Requirements

Install the `commitment-issues` binary first:
```bash
# macOS/Linux
curl -fsSL https://raw.githubusercontent.com/YOUR_USERNAME/Commitment-Issues/main/install.sh | bash

# Or build from source
make build
```

## Usage

1. Open a repository with merge conflicts in VS Code.
2. Open a conflicted file — the extension auto-detects conflict markers (`<<<<<<<`, `=======`, `>>>>>>>`).
3. Click the **$(git-merge) CI** button in the editor title bar, or run:
   - `CI: Resolve Conflict in Current File` from the Command Palette.
4. If the local verification score is at or above your configured threshold (default: 80), the resolution is automatically applied.
5. If the verification score is below threshold, a diff viewer opens showing the suggested resolution alongside the original so you can review and apply manually.

## Configuration

| Setting | Default | Description |
|---|---|---|
| `commitmentIssues.binaryPath` | `""` | Path to `commitment-issues` binary (auto-detects from PATH if empty) |
| `commitmentIssues.provider` | `"ollama"` | AI provider (`ollama`, `gemini`, `groq`) |
| `commitmentIssues.model` | `""` | Model name override |
| `commitmentIssues.minVerificationScore` | `80` | Minimum score (0-100) to auto-apply |
| `commitmentIssues.serverPort` | `8081` | Background analysis server port |
| `commitmentIssues.autoDetectConflicts` | `true` | Show status bar and prompt on opening conflict files |
