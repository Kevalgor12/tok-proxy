<h1 align="center"><img src="assets/banner.svg" alt="tok: trim output, keep what matters. Long output in, short version out." width="100%"></h1>

<p align="center">
<b>AI coding assistants read what their commands print, and long output uses up input tokens.</b><br>
<b>tok-proxy</b> runs the command for them, trims the noise, and passes on the part that matters.
</p>

<p align="center">
<a href="https://github.com/Kevalgor12/tok-proxy/actions/workflows/ci.yml"><img src="https://github.com/Kevalgor12/tok-proxy/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
</p>

<p align="center">
<a href="#install">Install</a> ·
<a href="#see-the-difference">See the difference</a> ·
<a href="#how-it-works">How it works</a> ·
<a href="#what-you-save">Savings</a> ·
<a href="#supported-ai-tools">AI tools</a> ·
<a href="#permissions">Permissions</a> ·
<a href="#commands">Commands</a> ·
<a href="#good-to-know">Good to know</a> ·
<a href="#privacy">Privacy</a> ·
<a href="#license">License</a>
</p>

The project is called tok-proxy, and the command is `tok`: **T**rim **O**utput, **K**eep what matters. What a command prints becomes input for the model, and a good part of it is often progress bars, passing tests, and hints. tok leaves those out. How much that saves depends on your commands: a lot for long test runs and diffs, little or nothing for short output. It doesn't shorten what the model writes back.

tok runs on your computer, without an account or telemetry. It works on the commands the assistant runs, and your own terminal stays as it is.

## Install

**Linux and macOS**

```bash
curl -fsSL https://raw.githubusercontent.com/Kevalgor12/tok-proxy/main/scripts/install.sh | sh
```

**Windows (PowerShell)**

```powershell
iwr -useb https://raw.githubusercontent.com/Kevalgor12/tok-proxy/main/scripts/install.ps1 | iex
```

Then restart your AI tool. To check the setup, and later to see an estimate of what tok saved:

```bash
tok doctor
tok gain
```

[Other ways to install](#more-ways-to-install) · [Update](#update) · [Uninstall](#uninstall)

## See the difference

A small shop project has 48 tests, and one of them fails. The assistant runs `go test -v ./...` to find out which. This is the output of one real run; yours will look different.

**Without tok, it reads 104 lines:**

```text
=== RUN   TestAddItem
--- PASS: TestAddItem (0.00s)
=== RUN   TestAddSameItemTwice
--- PASS: TestAddSameItemTwice (0.00s)
... and 100 more lines, with the one that matters somewhere in the middle
```

**With tok, it reads 7:**

```text
    cart_test.go:35: Discount(1999, 10) = 1809, want 1800
--- FAIL: TestDiscount (0.00s)
FAIL
FAIL	shop/cart	0.715s
FAIL
2 packages passed
[Full output: /home/you/.tok/tee/1798171413444575200_go-test.log]
```

If the assistant needs more, the last line says where the full output is, and `tok show` prints it.

## How it works

<p align="center"><img src="assets/how-it-works.svg" alt="The assistant wants to run git status. The hook puts tok in front. Your machine runs the real command. tok drops the noise. The assistant reads the short version." width="100%"></p>

tok runs the real command and returns its exit code ([with one exception](#flags)). What changes is the text the model reads:

- **Noise goes.** Progress bars, passing tests, hints, and the like.
- **The rest stays in order.** When a command fails, tok keeps the error lines and the end of the output.
- **Cuts are marked.** When tok cuts a long result, a line marks the place. It then saves the full output, as it also does when it shortens the output of a failing command, and says where.

| Command | What tok returns |
|---|---|
| git status, diff, log | short status, changed lines, one line per commit |
| jest, vitest, pytest, go test | failures with their messages and the summary, without the passing tests |
| npm, pnpm, yarn install | what was installed, warnings, and vulnerabilities, without progress lines |
| tsc, eslint, ruff | each issue with its place and message, grouped by file |
| ls, cat, grep, find | compact listings, code without comments, matched lines grouped by file |
| docker, kubectl logs | the log with repeated lines counted, up to its end |

<details>
<summary><b>Which commands the hook rewrites, and which it leaves alone</b></summary>

The hook rewrites the commands listed under [Proxy commands](#proxy-commands), also behind launchers such as `npx`, `python -m`, or `uv run`. In a line with several commands joined by `&&`, `||`, or `;`, it rewrites each one it knows. A few commands work only when someone types the `tok` form, and the list marks them.

The hook rewrites a command only when it can tell that the command does the same with tok in front. When in doubt, it leaves the command alone. It keeps `| head`, `| tail`, `| cat`, `2>&1`, `2>/dev/null`, and `< /dev/null` after the command, but not a head or tail that counts bytes or starts at a line, such as `tail -n +5`. After git or `diff` it keeps a head of up to 100 lines, and a tail of up to 50 lines only for commands such as `git status` and `git push`, because tok moves or shortens the lines a longer one would show. It leaves lines that define a shell function, other pipes and redirects, `$(...)`, heredocs, background commands, dev servers, watch modes, commands that run another program, such as `docker run` or `go run`, and tools you excluded in the [configuration](#configuration) alone. With `grep` or `rg` before `| head -N` or `| tail -N`, tok prints one line per match so the pipe keeps the same matches, and it stops the search as soon as head would. Other listings and downloads (`find`, `ls`, `curl`, `wget`, `gh`, `docker`, `kubectl`) are left alone with a head or tail pipe, because tok shortens their output and the pipe would cut tok's summary instead of the real lines.

tok starts the program itself, so a shell alias or function of the same name has no effect. If you need yours, add the name to `excludeCommands` in the [configuration](#configuration). Output longer than about 8 MB is not shortened: tok passes it on as it comes.

</details>

## What you save

<p align="center"><img src="assets/savings.svg" alt="Roughly how much shorter the output of eight commands gets, from over 95 percent for a large git diff to nothing for git log --oneline. The table below has the numbers." width="100%"></p>

These are rough numbers from one repository, not a promise. Long, repetitive output shrinks the most, and short output stays about the same. `tok gain` shows an estimate for your own work. It counts 4 bytes as one token, so the real number of tokens will differ a little.

<details>
<summary><b>The numbers behind the chart</b></summary>

Measured on tok's own repository and rounded:

| Command | Before, about | After, about | Shorter by |
|---|---|---|---|
| `git diff v0.4.5 v0.4.8` | 410 KB | 7 KB | over 95% |
| `grep -rn func internal` | 90 KB | 7 KB | about 90% |
| `git log -20 v0.4.10` | 6 KB | 1.5 KB | about 80% |
| `ls -la internal/handlers` | 1.5 KB | 0.5 KB | about 75% |
| `git show a511c20` | 13.5 KB | 5 KB | about 60% |
| `cat internal/handlers/git.go` | 16 KB | 6.5 KB | about 60% |
| `find . -name '*.go'` | 3 KB | 1.5 KB | about 40% |
| `git log --oneline -20 v0.4.10` | 1 KB | 1 KB | nothing |

</details>

### Asked twice, answered once

tok also caches read-only commands. If the assistant runs the same `git status` or `grep` again and the result has not changed, tok returns a small "unchanged" marker instead of the whole output.

<details>
<summary><b>When the marker appears</b></summary>

This works in Claude Code only, where tok can tell sessions apart, and only when the output goes straight to it and not through a pipe or into a file. tok doesn't use the marker for output from another session, from before the conversation was compacted or cleared, older than 30 minutes, or too long for Claude Code to have shown it in full, nor in a line with other commands that print something. Claude Code's subagents start with a fresh context, so they always get the full output.

tok can't notice when you rewind a conversation, so a marker may then point at output that is gone. The marker says how to get it back: the same command with `tok --no-cache` in front.

</details>

## Supported AI tools

| Tool | Mode |
|---|---|
| **Claude Code** | Automatic |
| **Antigravity** | Automatic |
| **Cursor** | Automatic (optional enforced mode) |
| Windsurf | Guided (optional enforced mode) |
| Devin Desktop | Guided |
| GitHub Copilot (VS Code) | Guided |
| Gemini CLI | Guided |
| Cline / Roo Code | Guided |

- **Automatic**: tok intercepts the command and trims the output on its own.
- **Guided**: tok adds a rule to the file where the tool keeps your global rules. The rule asks the assistant to run commands through tok, so the savings depend on the assistant following it.

`tok init` detects the tools you have installed and sets up each one for you. It keeps everything else in their settings as it is. When it can't read a settings file, for example because of a comment or a missing comma, it leaves that file alone and names the line.

<details>
<summary><b>Details for Claude Code, Cursor, and the enforced mode</b></summary>

For Claude Code it adds two hooks: one that rewrites Bash commands, and one at session start that lets tok tell sessions apart and notice when a conversation was compacted. If you set `CLAUDE_CONFIG_DIR`, tok uses the settings in that folder.

Cursor reads Claude Code's hooks from `~/.claude/settings.json`, so the two tools share one hook. `tok init --cursor` adds it there.

The enforced mode for Cursor and Windsurf is experimental. Its hook blocks a command that tok can shorten and tells the assistant to run it again through tok. Turn it on with `tok init --cursor --enforce` or `tok init --windsurf --enforce`.

</details>

## Permissions

> [!IMPORTANT]
> tok is built to stay out of approvals: a command that Claude Code would ask you about should still ask you.

- Commands that only read files in your project, such as `git status`, `ls`, or `grep`, run without a prompt, as they do without tok.
- If an allow rule in your settings covers a command, such as `Bash(npm test:*)`, it runs without a prompt too. In plan and auto mode, Claude Code decides.
- If a deny or ask rule may cover a command, tok leaves that command alone, so your rule works as you wrote it. The same goes for rules about files, such as `Read(./.env)`, and for commands you excluded from the sandbox.
- For anything else, Claude Code decides as usual. The prompt then shows the command as tok runs it, such as `tok npm install` (with the full path to tok if its folder isn't on your PATH), and "don't ask again" saves a rule for that form.

<details>
<summary><b>Where tok reads your rules, and what it can't see</b></summary>

tok reads the rules from Claude Code's settings, including the ones an administrator sets. It can't see rules from the command line (`--allowedTools` and `--disallowedTools`), from the `allowed-tools` of a skill, or from Windows administrator settings that apply in WSL. For those, add the tok form of the command as well, such as `Bash(tok npm install:*)`. If tok can't read a settings file, it leaves every command alone, and `tok doctor` names the file.

In Cursor and Antigravity, tok approves only plain commands that just read files in your project, without quotes, wildcards, pipes, or `&&`, and leaves every other decision to the app.

</details>

## More ways to install

The installer downloads the right binary for your system, checks that it runs, puts it in `~/.local/bin`, and sets up your AI tools. On Windows it also adds that folder to your PATH, so open a new terminal afterward. On Linux and macOS it prints the line to add if the folder is not on your PATH yet. The hooks work without it, but you need it to type `tok` yourself, and so do the tools that follow a rule (see [Supported AI tools](#supported-ai-tools)).

### Direct download

tok is one self-contained file and needs no runtime. The files below run on Windows 10, macOS 13, and Linux with kernel 3.2, or anything newer.

| System | Download |
|---|---|
| Linux x64 | [tok-linux-x64](https://github.com/Kevalgor12/tok-proxy/releases/latest/download/tok-linux-x64) |
| Linux arm64 | [tok-linux-arm64](https://github.com/Kevalgor12/tok-proxy/releases/latest/download/tok-linux-arm64) |
| macOS Intel | [tok-macos-x64](https://github.com/Kevalgor12/tok-proxy/releases/latest/download/tok-macos-x64) |
| macOS Apple Silicon | [tok-macos-arm64](https://github.com/Kevalgor12/tok-proxy/releases/latest/download/tok-macos-arm64) |
| Windows x64 | [tok-windows-x64.exe](https://github.com/Kevalgor12/tok-proxy/releases/latest/download/tok-windows-x64.exe) |

Every version is listed on the [Releases page](https://github.com/Kevalgor12/tok-proxy/releases).

<details>
<summary><b>Set up a downloaded file by hand</b></summary>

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

</details>

### Build from source

Needs Go 1.23 or newer. tok uses only the Go standard library, so a checkout builds with just the Go toolchain.

```bash
git clone https://github.com/Kevalgor12/tok-proxy.git
cd tok-proxy
go build -o tok ./cmd/tok
./tok init
```

On Windows, name it `tok.exe`: `go build -o tok.exe ./cmd/tok`, then `.\tok.exe init`.

The hooks are set up with the full path to tok. If you move the binary, run `tok init` again.

### Update

tok does not update itself. Run the same install command again to get the latest version. It sets up the hooks again for every tool it finds, including any you removed tok from, and turns the enforced mode off. `tok --version` prints the version you have.

## Commands

You don't have to type any of these for everyday use. Three are worth knowing.

| Command | What it shows |
|---|---|
| `tok gain` | An estimate of the tokens tok saved, and what they are worth |
| `tok show` | The last full output that tok shortened |
| `tok doctor` | Whether everything is set up right, and what to fix if not |

The complete lists are below, and in `tok --help`.

### Proxy commands

<details>
<summary><b>Everything tok can shorten</b></summary>

tok reads the first word of the command and trims the output to match.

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
| `tok proxy <cmd> [args]` * | Run as if tok were not there, only record the run |
| `tok summary <cmd> [args]` * | Run any command, show 30 lines of its output at most |
| `tok <any other command>` * | Blank lines removed, long output cut to its start, its end, and lines that look like errors |

\* The hook does not rewrite these. They work when you or the assistant type the `tok` form.

</details>

### Flags

<details>
<summary><b>Options that go before the command</b></summary>

Put flags before the command. Flags after the command name go to the command itself.

| Flag | Effect |
|---|---|
| `-u`, `--ultra-compact` | Show fewer lines |
| `-v`, `-vv`, `-vvv` | Print the savings after the output, then also the raw output, then also debug details |
| `--no-track` | Do not record this run |
| `--no-cache` | Bypass the output cache |
| `--no-stderr` | Drop the command's stderr (what `2>/dev/null` becomes) |
| `--exit-zero` | Exit with 0 when the command exits with 1. In Claude Code, the hook adds it to `grep`, `rg`, `find`, `diff`, `git diff`, and `git grep`, where 1 usually means "no match" or "different". Claude Code knows that about these commands, but would take it for an error of tok |
| `--head N`, `--tail N` | grep and rg only: keep the first or last N lines, for a following `\| head -N` or `\| tail -N`. `--head` stops the search after N lines |
| `--version` | Print version and exit |
| `-h`, `--help` | Print help and exit |

</details>

### Reports

<details>
<summary><b>Savings, usage, cost, and self-checks</b></summary>

| Command | What it shows |
|---|---|
| `tok gain` | An estimate of the tokens tok saved, and what they are worth |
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

</details>

### Usage data

<details>
<summary><b>Import what your AI tools used</b></summary>

These feed `tok stats` and `tok econ`. You can run them again at any time: tok counts each response once. ccusage knows the cost, and Claude Code's logs don't, so tok uses the ccusage records for the days that have them.

| Command | What it does |
|---|---|
| `tok usage ingest --claude-code [--since DATE]` | Read token usage from Claude Code's logs, from a day such as `2026-01-31` on |
| `tok usage ingest --ccusage [--since DATE]` | Read usage and cost from the ccusage tool, for the last 90 days by default (runs it with `npx` if it isn't installed) |
| `tok usage log --model NAME --input N --output N [...]` | Add one usage row by hand |
| `tok usage models` | List models seen in the local store |

</details>

### Setup and maintenance

<details>
<summary><b>Set up or remove single tools</b></summary>

| Command | What it does |
|---|---|
| `tok init` | Set up every AI tool found on this computer |
| `tok init --claude / --cursor / --copilot / --gemini / --windsurf / --cline / --antigravity` | Set up the tools named, even if tok doesn't find them. `--windsurf` also stands for Devin Desktop, `--cline` for Roo Code |
| `tok init --cursor --enforce`, `tok init --windsurf --enforce` | Turn on the enforced mode (experimental) |
| `tok init --uninstall` | Remove tok from every tool |
| `tok init --uninstall --gemini` | Remove tok from one tool |
| `tok init --show` | Same as `tok verify` |
| `tok version` | Version and local row counts |

</details>

## Configuration

tok keeps its data and settings in `~/.tok` (`C:\Users\<you>\.tok` on Windows). The config file `~/.tok/config.json` is created with sensible defaults on first run. You can adjust how much output tok keeps, which read-only commands to cache and for how long (`cache.ttlMinutes`, 30 by default), which commands to run untouched (`excludeCommands`, by the name of the tool, also behind `npx` and the like), and which folders to treat as noise. Add `tokenPricePer1k` to set what 1,000 saved tokens are worth in the reports. The default is 0.002 dollars, which is $2 per million tokens. A setting tok can't read keeps its default, and `tok doctor` names it.

<details>
<summary><b>Environment variables</b></summary>

| Variable | Effect |
|---|---|
| `TOK_HOME` | Data and config directory (default `~/.tok`) |
| `TOK_NO_TRACK=1` | Do not record this run |
| `TOK_NO_CACHE=1` | Bypass the output cache |
| `TOK_ULTRA_COMPACT=1` | Same as `-u` for every command |
| `TOK_PRICE` | Price of 1,000 tokens in dollars for the savings reports, instead of `tokenPricePer1k` |

</details>

## Good to know

- **tok can get something wrong.** It knows the output of many tools, but a new version of one may print something it doesn't expect. If a result looks odd, run the command with `tok proxy` in front to see it untouched, or add the tool to `excludeCommands`. A [short report](https://github.com/Kevalgor12/tok-proxy/issues) helps to fix it.
- **Claude Code on Windows gets the most real use.** Automated tests run on Windows, Linux, and macOS for every change. The hooks of the other AI tools follow their documentation, which can change, so run `tok verify` after you update one of them.
- **tok is young.** Versions still start with 0, and details may change between them.

## Privacy

tok runs on your machine, with no account, server, or telemetry. It makes no network calls of its own. The code is open, so you can check. Commands you run through it, such as `curl` or `npm install`, use the network as usual, and so does `tok usage ingest --ccusage` when `npx` has to fetch ccusage. All data stays in plain files under `~/.tok`.

tok records only:

- the name of the program and its subcommand, such as `git status` or `pnpm build`, never the full command
- the time of the run, byte counts, savings percentage, and run time
- for the output cache, hashes of the command, its output, and the session ID
- AI model names, token counts, cost, and session IDs, and only if you run `tok usage ingest` or `tok usage log`

When tok cuts a long result or shortens the output of a failing command, it keeps the full output in `~/.tok/tee` for about a day (50 files at most), so you or the assistant can read it with `tok show`. Set `tee.mode` to `never` in the config to turn this off.

`tok discover` reads your Claude Code transcripts on your machine and prints totals per command type. It stores nothing.

If something fails inside tok, it writes the error to `~/.tok/errors.log`, and that message can contain a file path. To check whether a hook fires, you can create an empty file `~/.tok/hook-debug`. While it exists, tok also logs the name of the first program in each command to `~/.tok/hook.log`.

Apart from that, tok doesn't record command text or arguments, command output, file or folder names, usernames, or anything from your source code.

## Uninstall

You can remove tok at any time. If you set `TOK_HOME`, delete that folder instead of `~/.tok`. Take tok out of your AI tools first, then delete the data and the binary.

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

## License

[MIT](LICENSE). Use it, change it, share it.
