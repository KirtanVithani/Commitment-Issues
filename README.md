# Commitment Issues

Commitment Issues shows a Git merge conflict as a map. Each conflicted file is drawn as two strands, ours and theirs, that leave their common base and run through the functions, classes and imports each side changed. Where the strands meet in a knot, you have a conflict. Open the knot to see the base, both versions and the result, then keep one side, keep both, edit the text, or ask a language model for a draft.

The analysis runs on your machine and needs no model. Nothing is written to a file until you press **Write to file**, and every write can be undone.

## Install

You need Git. On macOS and Linux, or in Git Bash on Windows:

```bash
curl -fsSL https://raw.githubusercontent.com/KirtanVithani/Commitment-Issues/main/install.sh | bash
```

This installs one program, `ci`, with the dashboard inside it. Run the same line again to update. To uninstall, delete the file at the path the installer printed.

## Use it

```bash
cd your-project
git merge some-branch     # stops with conflicts
ci                        # opens the dashboard in your browser
```

1. Click a red knot on the map, or press `J` for the next conflict.
2. Compare the base, ours and theirs. Keep one side, keep both, edit the text, or ask a model.
3. Press **Write to file**. You can undo it.
4. When a file has no conflicts left, press **Mark as resolved**.
5. Back in the terminal, press `Ctrl+C` and finish with `git commit`.

No conflict at hand? Try the sample: `ci demo ~/ci-demo && ci serve ~/ci-demo`.

Everything runs on your computer, and the dashboard cannot be reached from other machines.

## Commands

| Command | What it does |
| --- | --- |
| `ci` | Open the dashboard for the repository you are in |
| `ci serve [path]` | The same for another folder. `--port` sets the port, `--no-open` leaves the browser closed |
| `ci scan [path]` | List conflicted files |
| `ci analyze [path]` | Show the functions and classes each conflict touches |
| `ci resolve [path]` | Draft resolutions with a model. `--auto-apply` writes those that pass the checks |
| `ci compare --ours A --theirs B` | Compare two branches without touching the working tree |
| `ci report --ours A --theirs B` | Write a merge risk report as text, Markdown or JSON |
| `ci mergetool --install` | Register as a `git mergetool` |
| `ci ai` | List model providers. `ci ai use` picks one, `ci ai models` lists its models |
| `ci demo [dir]` | Create a sample repository, or a large one with `--files` |

`scan`, `analyze` and `compare` accept `--json`. Run any command with `--help` for all its flags.

## Choosing a model

Use the **Model** button in the web app, or `ci ai use`:

```bash
ci ai use ollama --model qwen2.5-coder:7b
ci ai use custom --url http://localhost:9000/v1 --model my-model
echo "$KEY" | ci ai use anthropic --key-stdin
```

- **On your computer:** Ollama (default), LM Studio, llama.cpp, vLLM, or any server that speaks the OpenAI chat API.
- **With an API key:** OpenAI, Anthropic, Google Gemini, Groq, OpenRouter, Mistral, DeepSeek.

With a hosted provider, the conflicting code and its context are sent to that provider.

The choice is saved in `commitment-issues/ai.json` in your user config folder, readable only by you. Command-line flags win over environment variables, which win over the saved choice.

<details>
<summary>Environment variables</summary>

| Variable | Meaning | Default |
| --- | --- | --- |
| `AI_PROVIDER`, `AI_MODEL`, `AI_BASE_URL`, `AI_API_KEY` | Provider choice | saved choice |
| `AI_TIMEOUT` | Time limit per request | `60s` |
| `AI_RETRIES`, `AI_RETRY_BACKOFF` | Retries after a temporary failure | `2`, `500ms` |
| `AI_CONFIDENCE_THRESHOLD` | Lowest confidence accepted, 0 to 100 | `70` |
| `AI_TARGET_PROMPT_TOKENS` | Prompt size to aim for, `0` for no limit | `8000` |
| `AI_MAX_PROMPT_BYTES`, `AI_MAX_RESPONSE_BYTES` | Hard limits | `524288`, `1048576` |
| `AI_PAYLOAD_FORMAT` | `toon` or `json` | `toon` |
| `AI_README_CONTEXT`, `AI_README_MAX_BYTES` | Include the start of the README in prompts | `true`, `4096` |
| `CACHE_DISK_ENABLED`, `CACHE_DIR`, `CACHE_MAX_DISK_BYTES` | Keep parsed files on disk between runs | `false` |
| `CACHE_MAX_ENTRIES`, `CACHE_MAX_MEMORY_BYTES` | In-memory cache limits | `10000`, `52428800` |
| `HISTORY_PERSIST_PATH` | Save scan history to this file | not saved |
| `CI_SETTINGS_FILE` | Use a different settings file | |

</details>

## Languages

Go, JavaScript, TypeScript, Python, Java, C, C++ and others are split into functions and classes; the full list is in `backend/internal/parser/tiers.go`. Conflicts in any other text file still appear, by line range.

## How it stays fast

- One `git grep` finds the conflicts and one `git cat-file --batch` reads every version.
- Only conflicted files are parsed, so cost follows the size of the conflict and not of the repository.
- Symbols are found by Tree-sitter queries running in C, across all cores.
- The server listens at once and streams files to the browser as they finish.
- The browser gets names and positions first. Code is fetched when you open a knot.
- The map is drawn on a canvas, and only the visible part is drawn.
- Moving light sits on its own thin layer, so the map itself is redrawn only when something changes. The pause button stops all motion, and the app starts paused if your system asks for reduced motion.

To try it at scale: `ci demo ./big --files 2400 --lines 250 --conflicts 60`.

## Project layout

```
backend/cmd/                 command line
backend/internal/
  git, parser, semantic      read versions, find symbols, compare the sides
  engine                     runs the analysis
  mergemap                   turns the analysis into lanes and nodes
  ai, settings, suggestions  model providers and drafts
  apply, patch, safeguard,
  resolutions, verification  write to files safely, and undo
  api, webui                 HTTP server and embedded web app
frontend/src/
  map/                       layout and canvas drawing
  inspector/                 base, ours, theirs and result
  components/                file list, preview, activity, model settings
  ui/                        icons, motion helpers, shared graphics
vscode-extension/            runs the server from VS Code
```

## Development

You need Go 1.26, Node 22.12 or later, and a C compiler (the parsers are C libraries).

```bash
make build                               # builds ./commitment-issues
make install                             # builds and installs it as ci
make lint
cd backend && go run . serve --port 8080 ../demo     # API for the web app
cd frontend && npm run dev               # web app with live reload
```

To publish a release, push a version tag such as `v1.0.0`. GitHub Actions builds every platform and attaches the files the installer downloads.

The server listens on `127.0.0.1` only, unless you pass `--allow-remote`. See [SECURITY.md](SECURITY.md).
