# tok: Node to Go migration

tok has been rewritten from Node/TypeScript to Go: a single native binary instead of a
bundled Node runtime, with the same behavior, CLI, and hook protocol.

**Status: complete.** All 10 phases are done - 15 `internal` packages plus `cmd/tok`, pure
standard library (`go.mod` has no `require`s), and the Node source has been removed.

## Why

- **Size:** the Node build was ~55 MB (bundled runtime). A Go binary is 4 to 5 MB.
- **No runtime:** Go compiles to a single binary. No Node, no pkg.
- **Cross-compile:** `GOOS`/`GOARCH` builds all five platform binaries from one machine, so
  the release drops pkg, the scarce Intel-mac runner, and the arm64 cross-build limits.
- **Zero dependencies:** the whole tool fits the standard library. `go.mod` has no requires.

## Layout

Organized by domain package (idiomatic Go), not by layer. `cmd/` wires; `internal/` works.

```
cmd/tok/main.go          entry point + command dispatch (wiring only)
internal/
  constants/             version, exit-code protocol
  config/                typed config: defaults, load/merge, env overrides
  store/                 local NDJSON/JSON store (savings, AI usage, cache, sessions, meta)
  cache/                 output cache: the "unchanged" marker for repeated reads
  run/                   execute real commands, capture output, save full output that tok cut
  filter/                shared ways to shorten text (dedup, strip-ansi, truncate, code)
  registry/              command-rewrite rules + the exit-code protocol
  hook/                  the hooks each AI tool runs, and the permission rules they respect
  handlers/              what to shorten for each command (git, docker, gh, files, ...)
  analytics/             gain, stats, econ, session, discover
  usage/                 AI-usage ingestion (Claude Code logs, ccusage)
  transcript/            finds and reads Claude Code's session logs
  install/               init: detect AI tools, add or remove hooks and rule files
  doctor/                doctor, verify, hook-test
  util/                  generic helpers: numbers, dates, tokens, paths, files
```

No external frameworks. `os/exec`, `encoding/json`, and a small flag parser cover a CLI of this
shape; cobra would add a dependency and binary weight for a flat `tok <cmd> [args]`
surface that doesn't need it.

## Phases

Each phase is one commit and builds green on its own. Bottom-up, so later phases import
earlier ones.

| # | Phase | Packages |
|---|---|---|
| 0 | Scaffold | `go.mod`, `cmd/tok`, `internal/constants`, this doc |
| 1 | Foundation | `internal/util`, `internal/config` |
| 2 | Store | `internal/store` |
| 3 | Runner + filters | `internal/run`, `internal/filter` |
| 4 | Registry + hook | `internal/registry`, `internal/hook` |
| 5 | Core handlers | `internal/handlers`: git, files, node, tsc |
| 6 | More handlers | docker, gh, infra, http, lang, build, pkg, tests, lint |
| 7 | Analytics | `internal/analytics`, `internal/usage` |
| 8 | Install + diagnostics | `internal/install`, `internal/doctor` |
| 9 | CLI wiring | full dispatch + help + global flags in `cmd/tok`, `internal/cache` |
| 10 | Release + cleanup | Go cross-compile workflow, installers, README; remove Node source |

The Node source stayed in place until phase 10 so nothing broke mid-migration; that phase
removed `src/`, `package.json`, `package-lock.json`, `tsconfig.json`, and the pkg/npm
tooling, and replaced the release workflow with a `GOOS`/`GOARCH` cross-compile that builds
all five platform binaries from one Linux runner.
