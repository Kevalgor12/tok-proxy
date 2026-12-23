package install

import "strings"

// GenerateAwarenessMd builds the instruction file dropped for AI tools that expose no
// command-rewrite hook (Windsurf, Cline, Copilot, Gemini): it nudges the model to prefix
// commands with `tok` voluntarily.
func GenerateAwarenessMd(version string) string {
	lines := []string{
		"<!-- tok-hook-version: " + version + " -->",
		"# tok awareness",
		"",
		"This project uses **tok** to compress shell command output before it reaches the AI's",
		"context window. Token consumption drops 60-99% on common developer commands with no",
		"loss of meaningful information.",
		"",
		"## Rule",
		"",
		"When you would run any of the following shell commands, prefix them with `tok`:",
		"",
		"| Instead of                | Run                  |",
		"| :------------------------ | :------------------- |",
		"| `git <args>`              | `tok git <args>`     |",
		"| `npm <args>` (or pnpm/yarn) | `tok npm <args>`     |",
		"| `pip` / `uv` / `bundle` / `gem` | `tok pip <args>` (etc.) |",
		"| `tsc` / `npx tsc`         | `tok tsc` / `tok npx tsc` |",
		"| `jest` / `vitest` / `mocha` | `tok jest` (etc.)   |",
		"| `pytest` / `rspec` / `rake test` | `tok pytest` (etc.) |",
		"| `go test` / `cargo test` / `cargo build` | `tok go test` (etc.) |",
		"| `eslint` / `prettier` / `biome` | `tok eslint` (etc.) |",
		"| `ruff` / `golangci-lint` / `rubocop` | `tok ruff <args>` (etc.) |",
		"| `gh pr list` / `gh issue list` | `tok gh pr list` (etc.) |",
		"| `ls <path>`               | `tok ls <path>`      |",
		"| `grep <pat> <path>`       | `tok grep <pat> <path>` |",
		"| `find <args>`             | `tok find <args>`    |",
		"| `docker <args>`           | `tok docker <args>`  |",
		"| `kubectl <args>`          | `tok kubectl <args>` |",
		"| `pulumi` / `terraform`    | `tok pulumi <args>` (etc.) |",
		"| `cat <file>`              | `tok cat <file>`     |",
		"| reading a JSON file       | `tok json <file>`    |",
		"",
		"Put `tok` in front of the command only; keep `| tail -N`, `| head -N` and `2>&1` after it,",
		"as in `tok go test ./... 2>&1 | tail -20`. Don't prefix dev servers, watch mode, or followed",
		"logs (`npm run dev`, `--watch`, `logs -f`): tok prints only once a command exits.",
		"",
		"For anything else, use the bare command. The exit code and side effects are always",
		"preserved - `tok` never silently swallows errors.",
		"",
		"If a tok-prefixed command isn't available on the system, fall back to the bare command.",
	}
	return strings.Join(lines, "\n") + "\n"
}
