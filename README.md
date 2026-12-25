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

tok always runs the real command and keeps its exit code. It only changes what the model sees. It leaves out lines it knows to be noise, such as progress and passing tests, and keeps the rest in the same order. When it has to cut a long result, a line marks the place. tok then saves the full output, as it also does when it shortens the output of a failing command, and says where. `tok show` prints it. A failing command always keeps its error lines and the end of its output.

| Command | What tok returns |
|---|---|
| git status, diff, log | short status, changed lines, one line per commit |
| jest, vitest, pytest, go test | failures with their messages and the summary, without the passing tests |
| npm, pnpm, yarn install | what was installed, warnings, and vulnerabilities, without progress lines |
| tsc, eslint, ruff | each issue with its place and message, grouped by file |
| ls, cat, grep, find | compact listings, code without comments, matched lines grouped by file |
| docker, kubectl logs | the log with repeated lines counted, up to its end |

How much you save depends on the output. Long, repetitive output shrinks the most, and short output passes through almost unchanged. Some examples, measured on tok's own repository:

| Command | Before | After | Reduction |
|---|---|---|---|
| `git diff v0.4.5 v0.4.8` | 411 KB | 7.1 KB | 98% |
| `grep -rn func internal` | 85 KB | 7.0 KB | 92% |
| `git log -20` | 6.6 KB | 1.4 KB | 79% |
| `cat internal/handlers/git.go` | 16.2 KB | 6.5 KB | 60% |
| `ls -la internal/handlers` | 1.4 KB | 0.4 KB | 73% |
| `git show a511c20` | 13.6 KB | 5.2 KB | 62% |
| `find . -name '*.go'` | 2.7 KB | 1.7 KB | 38% |
| `git log --oneline -20` | 1 KB | 1 KB | 0% |

`tok gain` shows the numbers for your own work.

tok also caches read-only commands. If the assistant runs the same `git status` or `grep` again and the result has not changed, tok returns a small "unchanged" marker instead of the whole output. This works in Claude Code only, where tok can tell sessions apart, and only when the output goes straight to it and not through a pipe or into a file. The marker never points at another session, at output from before the conversation was compacted or cleared, at output older than 30 minutes, or at output too long for Claude Code to have shown it in full. Claude Code's subagents start with a fresh context, so they always get the full output.

The hook rewrites the commands listed under [Proxy commands](#proxy-commands), also behind launchers such as `npx`, `python -m`, or `uv run`. In a line with several commands joined by `&&`, `||`, or `;`, it rewrites each one it knows. A few commands work only when someone types the `tok` form, and the list marks them.

The hook only rewrites a command when tok can run it with exactly the same meaning. It keeps `| head`, `| tail`, `| cat`, `2>&1`, `2>/dev/null`, and `< /dev/null` after the command, but not a head or tail that counts bytes or starts at a line, such as `tail -n +5`. After git or `diff` it keeps a head of up to 100 lines, and a tail of up to 50 lines only for commands such as `git status` and `git push`, because tok moves or shortens the lines a longer one would show. It leaves lines that define a shell function, other pipes and redirects, `$(...)`, heredocs, background commands, dev servers, watch modes, and commands that run another program, such as `docker run` or `go run`, alone. With `grep` or `rg` before `| head -N` or `| tail -N`, tok prints one line per match so the pipe keeps the same matches, and it stops the search as soon as head would. Other listings and downloads (`find`, `ls`, `curl`, `wget`, `gh`, `docker`, `kubectl`) are left alone with a head or tail pipe, because tok shortens their output and the pipe would cut tok's summary instead of the real lines.

## Supported AI tools

tok works in two modes:

- **Automatic**: tok intercepts the command and compresses the output on its own.
- **Guided**: tok adds a rule to the file where the tool keeps your global rules. The rule asks the assistant to run commands through tok, so the savings depend on the assistant following it.

| Tool | Mode |
|---|---|
| Claude Code | Automatic |
| Antigravity | Automatic |
| Cursor | Automatic (optional enforced mode) |
| Windsurf | Guided (optional enforced mode) |
| Devin Desktop | Guided |
| GitHub Copilot (VS Code) | Guided |
| Gemini CLI | Guided |
| Cline / Roo Code | Guided |

`tok init` detects the tools you have installed and sets up each one for you. It keeps everything else in their settings as it is. When it can't read a settings file, for example because of a comment or a missing comma, it leaves that file alone and names the line.

For Claude Code it adds two hooks: one that rewrites Bash commands, and one at session start that lets tok tell sessions apart and notice when a conversation was compacted. If you set `CLAUDE_CONFIG_DIR`, tok uses the settings in that folder.

Cursor reads Claude Code's hooks from `~/.claude/settings.json`, so the two tools share one hook. `tok init --cursor` adds it there.

The enforced mode for Cursor and Windsurf is experimental. Its hook blocks a command that tok can shorten and tells the assistant to run it again through tok. Turn it on with `tok init --cursor --enforce` or `tok init --windsurf --enforce`.

## Permissions

tok does not approve a command that Claude Code would have asked you about:

- Commands that only read files in your project, such as `git status`, `ls`, or `grep`, run without a prompt, as they do without tok.
- If an allow rule in your settings covers a command, such as `Bash(npm test:*)`, it runs without a prompt too. In plan and auto mode, Claude Code decides.
- If a deny or ask rule may cover a command, tok leaves that command alone, so your rule works as you wrote it. The same goes for rules about files, such as `Read(./.env)`, and for commands you excluded from the sandbox.
- For anything else, Claude Code decides as usual. The prompt then shows the command as tok runs it, such as `tok npm install`, and "don't ask again" saves a rule for that form.

tok reads the rules from Claude Code's settings, including the ones an administrator sets. It can't see rules from the command line (`--allowedTools` and `--disallowedTools`), from the `allowed-tools` of a skill, or from Windows administrator settings that apply in WSL. For those, add the tok form of the command as well, such as `Bash(tok npm install:*)`. If tok can't read a settings file, it leaves every command alone, and `tok doctor` names the file.

In Cursor and Antigravity, tok approves only plain commands that just read files in your project, without quotes, wildcards, pipes, or `&&`, and leaves every other decision to the app.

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

The installer downloads the right binary for your system, checks that it runs, puts it in `~/.local/bin`, and sets up your AI tools. On Windows it also adds that folder to your PATH, so open a new terminal afterward. On Linux and macOS it prints the line to add if the folder is not on your PATH yet.

### Update

tok does not update itself. Run the same install command again to get the latest version. It sets up the hooks again for every tool it finds, including any you removed tok from, and turns the enforced mode off. `tok --version` prints the version you have.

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

On Linux and macOS, rename it to `tok`, make it executable, and move it to a folder on your PATH:

```bash
mkdir -p ~/.local/bin
mv tok-linux-x64 ~/.local/bin/tok
chmod +x ~/.local/bin/tok
```

Apple has not notarized the macOS binary, so the first run may be blocked. Clear the flag once:

```bash
xattr -dr com.apple.quarantine ~/.local/bin/tok
```

Then set up the hooks:

```bash
tok init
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

On Windows, name it `tok.exe`: `go build -o tok.exe ./cmd/tok`, then `.\tok.exe init`.

The hooks call tok by its full path. If you move the binary, run `tok init` again.

## Quick start

1. Install tok using any method above.
2. Restart your AI tool so it loads the hooks.
3. Confirm everything is wired up:

```bash
tok doctor
```

`tok doctor` checks the binary, your PATH, the data files, the config, and the setup in every AI tool it finds, and tells you what to fix if anything is off. `tok verify` lists every supported tool and how tok is set up in it.

After a few sessions, see what you saved:

```bash
tok gain
```

## Commands

Run `tok --help` at any time for the complete list. tok reads the first word of the command and applies the matching compression.

### Proxy commands

| Command | What it does |
|---|---|
| `tok git <args>` | Short status, log, and diffs. Other commands lose only the transfer progress |
| `tok npm / pnpm / yarn <args>` | No progress, funding, or notice lines |
| `tok pip / uv / bundle / gem / prisma <args>` | No download or resolver lines |
| `tok tsc <args>` | TypeScript errors grouped by file |
| `tok jest / vitest / mocha <args>` | Failures and the summary, without the passing tests |
| `tok pytest / rspec <args>` | Same for Python and Ruby tests |
| `tok rake test`, `tok playwright test` | Same for Minitest and Playwright |
| `tok go <test, build, vet>` | Failures and compiler messages, passing packages counted |
| `tok cargo <test, build, clippy>` | Same for Rust |
| `tok eslint / biome / prettier <args>` | Lint issues with their place and rule |
| `tok ruff / golangci-lint / rubocop <args>` | Same, without the code frames |
| `tok next build` | Warnings, errors, and routes, without the progress lines |
| `tok gh <pr, issue, run> ...` | GitHub CLI tables become one short line per row; `--json`, `--jq` and `--template` output is kept as is |
| `tok ls [path]` | Compact listing from your own ls |
| `tok tree [path]` * | Tree view, noise folders hidden. `-L N` sets the depth, `-I PATTERN` hides more |
| `tok cat <file>` * | Code-aware filtering |
| `tok grep / rg <pattern> [path]` | Matched lines grouped by file |
| `tok find [args]` | Compact list |
| `tok diff <a> <b>` | Changed lines with one line of context, or as many as `-U` asks for |
| `tok json <file>` * | Keys and types only, values hidden |
| `tok smart <file>` * | Short file summary |
| `tok docker <args>` | Tables without padding, logs with repeated lines counted, no build or pull progress |
| `tok kubectl <args>` | Same for tables and logs |
| `tok pulumi / terraform <args>` | What will change, without the unchanged attributes |
| `tok curl / wget <args>` | No progress meter. A large JSON body becomes its structure, a web page its text (for wget, when it prints the body with `-O -`) |
| `tok env` * | Variable names only, values hidden. `tok printenv NAME` prints that one value, and `tok env NAME=x program` what the program prints |
| `tok err <cmd> [args]` * | Run a command, return only its stderr |
| `tok proxy <cmd> [args]` * | Run without filtering, only record the run |
| `tok summary <cmd> [args]` * | Run any command, show 30 lines of its output at most |
| `tok <any other command>` * | Repeated lines removed, long output cut |

\* The hook does not rewrite these. They work when you or the assistant type the `tok` form.

### Flags

Put flags before the command. Flags after the command name go to the command itself.

| Flag | Effect |
|---|---|
| `-u`, `--ultra-compact` | Show fewer lines |
| `-v`, `-vv`, `-vvv` | Print the savings after the output, then also the raw output, then also debug details |
| `--no-track` | Do not record this run |
| `--no-cache` | Bypass the output cache |
| `--no-stderr` | Drop the command's stderr (what `2>/dev/null` becomes) |
| `--head N`, `--tail N` | grep and rg only: keep the first or last N lines, for a following `\| head -N` or `\| tail -N`. `--head` stops the search after N lines |
| `--version` | Print version and exit |
| `-h`, `--help` | Print help and exit |

### Reports

| Command | What it shows |
|---|---|
| `tok gain` | How many tokens tok saved, and what they are worth |
| `tok gain --graph / --history / --daily` | Chart, last 20 commands, and per-day views |
| `tok gain --format json` | Export as JSON |
| `tok stats` | Tokens your AI tools used, by model, with the cost where it is known |
| `tok stats --model NAME` | Filter by model name |
| `tok stats --daily / --weekly / --monthly / --graph` | Period views |
| `tok stats --export json / csv` | Export |
| `tok econ` | What your AI usage cost, and what the saved tokens are worth next to it |
| `tok econ --daily / --weekly / --monthly` | Period breakdown |
| `tok econ --export json / csv` | Export. The CSV has one line per day |
| `tok cache` | Output cache stats |
| `tok cache --list / --clear` | List reused commands, or empty the cache |
| `tok show [N] / --list` | Print a full output tok saved when it shortened a result |
| `tok session` | Share of commands tok shortened, per stretch of activity (a gap over 30 minutes starts a new one) |
| `tok discover [--days N]` | Commands in recent Claude Code sessions that tok doesn't handle, by output size (last 7 days by default) |
| `tok doctor` | Full self-check |
| `tok verify` | How tok is set up in each AI tool |
| `tok hook-test` | Send test commands through the hook and check its answers |

Days, weeks, and months in the reports follow your computer's time zone.

### Usage data

These feed `tok stats` and `tok econ`. You can run them again at any time: tok counts each response once. ccusage knows the cost, and Claude Code's logs don't, so tok uses the ccusage records for the days that have them.

| Command | What it does |
|---|---|
| `tok usage ingest --claude-code [--since DATE]` | Read token usage from Claude Code's logs, from a day such as `2026-01-31` on |
| `tok usage ingest --ccusage [--since DATE]` | Read usage and cost from the ccusage tool, for the last 90 days by default (runs it with `npx` if it isn't installed) |
| `tok usage log --model NAME --input N --output N [...]` | Add one usage row by hand |
| `tok usage models` | List models seen in the local store |

### Setup and maintenance

| Command | What it does |
|---|---|
| `tok init` | Set up every AI tool found on this computer |
| `tok init --claude / --cursor / --copilot / --gemini / --windsurf / --cline / --antigravity` | Set up the tools named, even if tok doesn't find them. `--windsurf` also stands for Devin Desktop, `--cline` for Roo Code |
| `tok init --cursor --enforce`, `tok init --windsurf --enforce` | Turn on the enforced mode (experimental) |
| `tok init --uninstall` | Remove tok from every tool |
| `tok init --uninstall --gemini` | Remove tok from one tool |
| `tok init --show` | Same as `tok verify` |
| `tok version` | Version and local row counts |

## Configuration

tok keeps its data and settings in `~/.tok` (`C:\Users\<you>\.tok` on Windows). The config file `~/.tok/config.json` is created with sensible defaults on first run. You can adjust compression limits, which read-only commands to cache and for how long (`cache.ttlMinutes`, 30 by default), which commands to run untouched (`excludeCommands`, by the name of the tool, also behind `npx` and the like), and which folders to treat as noise. Add `tokenPricePer1k` to set what 1,000 saved tokens are worth in the reports. The default is 0.002 dollars, which is $2 per million tokens. A setting tok can't read keeps its default, and `tok doctor` names it.

Common environment variables:

| Variable | Effect |
|---|---|
| `TOK_HOME` | Data and config directory (default `~/.tok`) |
| `TOK_NO_TRACK=1` | Do not record this run |
| `TOK_NO_CACHE=1` | Bypass the output cache |
| `TOK_ULTRA_COMPACT=1` | Same as `-u` for every command |
| `TOK_PRICE` | Price of 1,000 tokens in dollars for the savings reports, instead of `tokenPricePer1k` |

## Privacy

tok runs entirely on your machine, with no account, server, or telemetry. It makes no network calls of its own. Commands you run through it, such as `curl` or `npm install`, use the network as usual, and so does `tok usage ingest --ccusage` when `npx` has to fetch ccusage. All data stays in plain files under `~/.tok`.

tok records only:

- the name of the program and its subcommand, such as `git status` or `pnpm build`, never the full command
- the time of the run, byte counts, savings percentage, and run time
- for the output cache, hashes of the command, its output, and the session ID
- AI model names, token counts, cost, and session IDs, and only if you run `tok usage ingest` or `tok usage log`

When tok cuts a long result or shortens the output of a failing command, it keeps the full output in `~/.tok/tee` for about a day (50 files at most), so you or the assistant can read it with `tok show`. Set `tee.mode` to `never` in the config to turn this off.

`tok discover` reads your Claude Code transcripts on your machine and prints totals per command type. It stores nothing.

If something fails inside tok, it writes the error to `~/.tok/errors.log`, and that message can contain a file path. To check whether a hook fires, you can create an empty file `~/.tok/hook-debug`. While it exists, tok also logs the name of the first program in each command to `~/.tok/hook.log`.

Apart from that, tok never records command text or arguments, command output, file or folder names, usernames, or anything from your source code.

## Uninstall

You can remove tok completely from any OS. If you set `TOK_HOME`, delete that folder instead of `~/.tok`. Take tok out of your AI tools first, then delete the data and the binary.

**1. Remove tok from your AI tools:**

```bash
tok init --uninstall
```

To remove tok from one tool only, name it, for example `tok init --uninstall --gemini`.

Cursor and Claude Code share one hook, so `tok init --uninstall --claude` turns tok off in both. To keep it in Cursor, run `tok init --cursor --enforce` afterward, which gives Cursor a hook of its own. Turning tok off in Cursor but not in Claude Code is not supported.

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
