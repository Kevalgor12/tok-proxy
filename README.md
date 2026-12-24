# tok

Save tokens when your AI coding assistant runs shell commands. tok compresses noisy command output (test runs, installs, builds, git, logs) into short summaries before it reaches the model, so you pay for less. Everything runs on your machine. No account, no server, no telemetry.

## Contents

- [What it is](#what-it-is)
- [Why use it](#why-use-it)
- [How it saves tokens](#how-it-saves-tokens)
- [Supported AI tools](#supported-ai-tools)
- [Permissions](#permissions)
- [Supported operating systems](#supported-operating-systems)
- [Download and install](#download-and-install)
- [Quick start](#quick-start)
- [Commands](#commands)
- [Configuration](#configuration)
- [Privacy](#privacy)
- [Uninstall](#uninstall)

## What it is

AI coding assistants run shell commands for you and send the output back to the model so it can decide what to do next. That output is often long and repetitive, and every line of it costs tokens. tok sits between the assistant and your shell. It runs the real command, keeps the part that matters, and hands back a compact version.

Your own terminal is not affected. tok only touches commands the assistant runs inside its own shell.

## Why use it

- Long command output is mostly noise. A passing test suite, a clean install, or a full `git status` can be hundreds or thousands of tokens that add nothing useful.
- Tokens cost money and fill the context window. Shrinking command output lowers the bill and leaves more room for real work.
- It is fully local. tok never sends your commands or output anywhere.

## How it saves tokens

Example with `git status`:

```
Without tok
  assistant runs: git status
  the full output, with every heading and hint, goes to the model

With tok
  the hook runs it as: tok git status
  tok runs the real git status on your machine
  tok returns the branch and one short line per changed file:
    ## main...origin/main
     M src/app.ts
    ?? notes.md
```

tok always runs the real command and keeps its exit code. It only changes what the model sees. When tok shortens a result it says so and saves the full output, which `tok show` prints. A failing command always keeps its error lines and the end of its output.

Typical reductions:

| Command | What tok returns | Reduction |
|---|---|---|
| git status, diff, log | short status, changed lines, one line per commit | 50 to 95 percent |
| jest, vitest, pytest, go test | failures with their messages, summary when green | 95 to 99 percent |
| npm, pnpm, yarn install | installed count and new packages | 85 to 98 percent |
| tsc, eslint, ruff | issues grouped by file and rule | 75 to 90 percent |
| ls, cat, grep, find | compact listings, code aware, matched lines grouped by file | 50 to 90 percent |
| docker, kubectl logs | repeated lines removed | 70 to 99 percent |

tok also caches read-only commands. If the assistant runs the same `git status` or `cat` again and the result has not changed, tok returns a small "unchanged" marker instead of the whole output. The marker only points back at output the model can still see: from the same session, from the last 30 minutes, and never from before the conversation was compacted or cleared. Subagents start with a fresh context, so they always get the full output.

The hook only rewrites a command when tok can run it with exactly the same meaning. It keeps `| head`, `| tail`, `2>&1`, and `2>/dev/null` after the command, and leaves other pipes, `$(...)`, redirects, dev servers, and watch modes alone. With `grep` or `rg` before `| head -N` or `| tail -N`, tok prints one line per match so the pipe keeps the same matches, and it stops the search as soon as head would. Other listings and downloads (`find`, `ls`, `curl`, `wget`, `gh`) are left alone with a head or tail pipe, because tok shortens their output and the pipe would cut tok's summary instead of the real lines.

## Supported AI tools

tok works in two modes:

- **Automatic**: tok intercepts the command and compresses the output on its own.
- **Guided**: tok adds a usage rule that asks the assistant to run commands through tok. Savings depend on the assistant following the rule.

| Tool | Mode |
|---|---|
| Claude Code | Automatic |
| Antigravity | Automatic |
| Cursor | Automatic |
| Windsurf | Guided (optional enforced mode) |
| GitHub Copilot (VS Code) | Guided |
| Gemini CLI | Guided |
| Cline / Roo Code | Guided |

`tok init` detects the tools you have installed and sets up each one for you. For Claude Code it adds two hooks: one that rewrites Bash commands, and one at session start that lets tok tell sessions apart and notice when a conversation was compacted.

## Permissions

tok does not approve a command that Claude Code would have asked you about:

- Commands that only read files in your project, such as `git status`, `ls`, or `grep`, run without a prompt, as they do without tok.
- If an allow rule in your settings covers a command, such as `Bash(npm test:*)`, it runs without a prompt too. In plan and auto mode, Claude Code decides.
- If a deny or ask rule may cover a command, tok leaves that command alone, so your rule works as you wrote it. The same goes for rules about files, such as `Read(./.env)`, and for commands you excluded from the sandbox.
- For anything else, Claude Code decides as usual. The prompt then shows the command as tok runs it, such as `tok npm install`, and "don't ask again" saves a rule for that form.

tok reads the rules from Claude Code's settings, including the ones an administrator sets. It can't see rules from the command line (`--allowedTools` and `--disallowedTools`), from the `allowed-tools` of a skill, or from Windows administrator settings that apply in WSL. For those, add the tok form of the command as well, such as `Bash(tok npm install:*)`. If tok can't read a settings file, it leaves every command alone, and `tok doctor` names the file.

In Cursor and Antigravity, tok approves only plain commands that just read files in your project, without quotes, pipes, or `&&`, and leaves every other decision to the app.

## Supported operating systems

| OS | Architectures |
|---|---|
| Linux | x64, arm64 |
| macOS | Intel (x64), Apple Silicon (arm64) |
| Windows | x64 |

## Download and install

tok is a single self-contained binary. No Node, no runtime, nothing else to install.

### One-line install (recommended)

Linux and macOS:

```bash
curl -fsSL https://raw.githubusercontent.com/Kevalgor12/tok-proxy/main/scripts/install.sh | sh
```

Windows (PowerShell):

```powershell
iwr -useb https://raw.githubusercontent.com/Kevalgor12/tok-proxy/main/scripts/install.ps1 | iex
```

The installer downloads the right binary for your system, puts it in `~/.local/bin`, adds that folder to your PATH, and sets up the hooks. Open a new terminal afterward so the PATH change takes effect.

### Direct download

Prefer to grab the file yourself? Download the build for your system:

| OS | Download |
|---|---|
| Linux x64 | [tok-linux-x64](https://github.com/Kevalgor12/tok-proxy/releases/latest/download/tok-linux-x64) |
| Linux arm64 | [tok-linux-arm64](https://github.com/Kevalgor12/tok-proxy/releases/latest/download/tok-linux-arm64) |
| macOS Intel | [tok-macos-x64](https://github.com/Kevalgor12/tok-proxy/releases/latest/download/tok-macos-x64) |
| macOS Apple Silicon | [tok-macos-arm64](https://github.com/Kevalgor12/tok-proxy/releases/latest/download/tok-macos-arm64) |
| Windows x64 | [tok-windows-x64.exe](https://github.com/Kevalgor12/tok-proxy/releases/latest/download/tok-windows-x64.exe) |

Every version is listed on the [Releases page](https://github.com/Kevalgor12/tok-proxy/releases).

On Linux and macOS, rename it to `tok`, make it executable, move it onto your PATH, and set up the hooks:

```bash
mv tok-linux-x64 tok
chmod +x tok
mv tok ~/.local/bin/
tok init
```

On macOS the binary is unsigned, so the first run may be blocked. Clear the flag once:

```bash
xattr -dr com.apple.quarantine ~/.local/bin/tok
```

On Windows, rename the file to `tok.exe`, move it to a folder on your PATH (for example `%USERPROFILE%\.local\bin`), then run:

```powershell
tok init
```

### Build from source

Needs Go 1.23 or newer. tok uses only the Go standard library, so a checkout builds with just the Go toolchain.

```bash
git clone https://github.com/Kevalgor12/tok-proxy.git
cd tok-proxy
go build -o tok ./cmd/tok
./tok init
```

## Quick start

1. Install tok using any method above.
2. Restart your AI tool so it loads the hooks.
3. Confirm everything is wired up:

```bash
tok doctor
```

`tok doctor` checks the binary, your PATH, the data files, and each hook, and tells you what to fix if anything is off.

After a few sessions, see what you saved:

```bash
tok gain
```

## Commands

Run `tok --help` at any time for the complete list. tok reads the first word of the command and applies the matching compression.

### Proxy commands

| Command | What it does |
|---|---|
| `tok git <args>` | Compressed git output |
| `tok npm / pnpm / yarn <args>` | Compressed package manager output |
| `tok pip / uv / bundle / gem / prisma <args>` | Installs become counts, codegen becomes one line |
| `tok tsc <args>` | TypeScript errors grouped by file and code |
| `tok jest / vitest / mocha <args>` | Failures when red, summary when green |
| `tok pytest / rspec <args>` | Python and Ruby test results |
| `tok rake test`, `tok playwright test` | Minitest and Playwright results |
| `tok go <test, build, vet>` | Go tests and build output |
| `tok cargo <test, build, clippy>` | Rust tests and compiler output |
| `tok eslint / biome / prettier <args>` | Lint issues grouped by rule and file |
| `tok ruff / golangci-lint / rubocop <args>` | Diagnostics grouped by code |
| `tok next build` | Build output, route table dropped |
| `tok gh <pr, issue, run> ...` | GitHub CLI tables become counts plus one short line per row; `--json`, `--jq` and `--template` output is kept as is |
| `tok ls [path]` | Compact listing from your own ls |
| `tok tree [path]` | Tree view, noise folders hidden |
| `tok cat <file>` | Code-aware filtering |
| `tok grep / rg <pattern> [path]` | Matched lines grouped by file |
| `tok find [args]` | Compact list |
| `tok diff <a> <b>` | Changed lines with one line of context |
| `tok json <file>` | Keys and types only |
| `tok smart <file>` | Short file summary |
| `tok docker <args>` | Deduplicated, error focused |
| `tok kubectl <args>` | Same as docker |
| `tok pulumi / terraform <args>` | Infra plans become a change summary |
| `tok curl / wget <args>` | Large bodies compressed (for wget, when it prints the body with `-O -`) |
| `tok env` | Variable names only, values hidden |
| `tok err <cmd> [args]` | Run a command, return only its errors |
| `tok proxy <cmd> [args]` | Run without filtering, record the run only |
| `tok summary <cmd> [args]` | Run any command, generic summary |

### Flags

Put flags before the command. Flags after the command name go to the command itself.

| Flag | Effect |
|---|---|
| `-u`, `--ultra-compact` | Maximum compression |
| `-v`, `-vv`, `-vvv` | Verbose, very verbose, debug |
| `--no-track` | Do not record this run |
| `--no-cache` | Bypass the output cache |
| `--no-stderr` | Drop the command's stderr (what `2>/dev/null` becomes) |
| `--head N`, `--tail N` | grep and rg only: keep the first or last N lines, for a following `\| head -N` or `\| tail -N`. `--head` stops the search after N lines |
| `--version` | Print version and exit |
| `--help` | Print help and exit |

### Reports

| Command | What it shows |
|---|---|
| `tok gain` | How many tokens tok saved |
| `tok gain --graph / --history / --daily` | Chart, history, and per-day views |
| `tok gain --format json` | Export as JSON |
| `tok stats` | AI token consumption |
| `tok stats --model NAME` | Filter by model name |
| `tok stats --daily / --weekly / --monthly / --graph` | Period views |
| `tok stats --export json / csv` | Export |
| `tok econ` | Cost, savings, and return on spend |
| `tok econ --daily / --weekly / --monthly` | Period breakdown |
| `tok cache` | Output cache stats |
| `tok cache --list / --clear` | List reused commands, or empty the cache |
| `tok show [N] / --list` | Print a full output tok saved when it shortened a result |
| `tok session` | Adoption per conversation |
| `tok discover [--days N]` | Commands in recent Claude Code sessions that tok doesn't handle, by output size |
| `tok doctor` | Full self-check |
| `tok verify` | Hook status per tool |

### Usage data

These feed `tok stats` and `tok econ`.

| Command | What it does |
|---|---|
| `tok usage ingest --claude-code [--since DATE]` | Read token usage from Claude Code logs |
| `tok usage ingest --ccusage [--since DATE]` | Read usage from the ccusage tool |
| `tok usage log --model NAME --input N --output N [...]` | Add one usage row by hand |
| `tok usage models` | List models seen in the local store |

### Setup and maintenance

| Command | What it does |
|---|---|
| `tok init` | Detect all tools and set up hooks |
| `tok init --claude / --cursor / --copilot / --gemini / --windsurf / --cline / --antigravity` | Set up one tool |
| `tok init --uninstall` | Remove all hooks |
| `tok init --uninstall --gemini` | Remove tok from one tool |
| `tok init --show` | Show hook status |
| `tok version` | Version and local row counts |

## Configuration

tok keeps its data and settings in `~/.tok` (`C:\Users\<you>\.tok` on Windows). The config file `~/.tok/config.json` is created with sensible defaults on first run. You can adjust compression limits, token pricing, which read-only commands to cache and for how long (`cache.ttlMinutes`, 30 by default), and which folders to treat as noise. A missing or invalid config falls back to defaults, so tok never breaks on a bad file.

Common environment variables:

| Variable | Effect |
|---|---|
| `TOK_HOME` | Data and config directory (default `~/.tok`) |
| `TOK_NO_TRACK=1` | Do not record this run |
| `TOK_NO_CACHE=1` | Bypass the output cache |
| `TOK_ULTRA_COMPACT=1` | Force maximum compression |
| `TOK_PRICE` | Override the token price used in reports |

## Privacy

tok runs entirely on your machine. It makes no network calls and has no account, server, or telemetry. All data stays in plain files under `~/.tok`.

tok records only:

- the command category (`git`, `npm`, `tsc`), never the full command
- byte and token counts, savings percentage, and run time
- AI model names and token counts, and only if you run `tok usage ingest`

When a command fails or tok shortens its output, tok keeps the full output in `~/.tok/tee` for up to a day (50 files at most), so you or the assistant can read it with `tok show`. Set `tee.mode` to `never` in the config to turn this off.

`tok discover` reads your Claude Code transcripts on your machine and prints totals per command type. It stores nothing.

Apart from those saved outputs, tok never records command text or arguments, command output, file or folder names, usernames, or anything from your source code.

## Uninstall

You can remove tok completely from any OS. Remove the hooks first, then delete the data and the binary.

**1. Remove all hooks:**

```bash
tok init --uninstall
```

To remove tok from one tool only, name it, for example `tok init --uninstall --gemini`. Cursor and Claude Code share one hook, so `--uninstall --claude` turns tok off in both.

**2. Delete the local data and config.**

Linux and macOS:

```bash
rm -rf ~/.tok
```

Windows (PowerShell):

```powershell
Remove-Item -Recurse -Force "$HOME\.tok"
```

**3. Delete the binary.**

Linux and macOS:

```bash
rm ~/.local/bin/tok
```

Windows (PowerShell):

```powershell
Remove-Item "$HOME\.local\bin\tok.exe"
```

If you added `~/.local/bin` to your PATH only for tok, you can remove that entry as well. On Windows the PATH is under System Properties, Environment Variables.
