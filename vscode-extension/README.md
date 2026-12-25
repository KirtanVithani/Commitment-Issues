# Commitment Issues — VS Code Extension

AI-powered Git merge conflict resolution using AST-aware semantic analysis.

Use a local model (Ollama, LM Studio, llama.cpp, vLLM) and nothing leaves your machine, or bring an API key for a hosted one.

## Requirements

Install the `commitment-issues` binary first:
```bash
# macOS/Linux
curl -fsSL https://raw.githubusercontent.com/KirtanVithani/Commitment-Issues/main/install.sh | bash

# Or build from source
make build
```

## Usage

1. Open a repository with merge conflicts in VS Code.
2. Open a conflicted file — the extension auto-detects conflict markers (`<<<<<<<`, `=======`, `>>>>>>>`).
3. Click the **$(git-merge) CI** button in the editor title bar, or run:
   - `CI: Resolve Conflict in Current File` from the Command Palette.
4. Review the proposed diff in the side-by-side viewer and confirm applying it (or set `commitmentIssues.autoApplyAboveThreshold` to `true` to apply automatically when the verification score meets `commitmentIssues.minVerificationScore`).

## Configuration

| Setting | Default | Description |
|---|---|---|
| `commitmentIssues.binaryPath` | `""` | Path to `commitment-issues` binary (auto-detects from PATH if empty) |
| `commitmentIssues.provider` | `""` | Provider id from `ci ai`; empty uses your saved choice |
| `commitmentIssues.model` | `""` | Model name override |
| `commitmentIssues.minVerificationScore` | `80` | Score threshold (0-100) used when `autoApplyAboveThreshold` is enabled |
| `commitmentIssues.autoApplyAboveThreshold` | `false` | Apply automatically without prompting when score meets `minVerificationScore` |
| `commitmentIssues.serverPort` | `8081` | Background analysis server port |
| `commitmentIssues.autoDetectConflicts` | `true` | Show status bar and prompt on opening conflict files |
