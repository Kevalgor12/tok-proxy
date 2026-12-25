package registry

import (
	"regexp"
	"slices"
	"strings"
)

// The tools tok has a handler for, by the kind of launcher that may start them.
var (
	jsTools = set("tsc jest vitest mocha eslint prettier biome prisma playwright next")
	pyTools = set("pytest ruff pip")
	rbTools = set("rspec rubocop rake")
	tools   = set("git npm pnpm yarn docker kubectl gh ls grep rg find diff go cargo golangci-lint " +
		"pip pip3 uv bundle gem curl wget pulumi terraform")

	// onlySubcommands names what tok handles of a tool whose other commands print something else.
	onlySubcommands = map[string]map[string]bool{
		"playwright": set("test"),
		"next":       set("build lint"),
		"rake":       set("test"),
		"pulumi":     set("preview up destroy"),
		"terraform":  set("plan apply"),
	}

	pythonRe = regexp.MustCompile(`^(?:python[0-9.]*|py)$`)
)

// valueOptions lists options that take the next argument as their value and can come before
// the subcommand.
var valueOptions = map[string]map[string]bool{
	"git": set("-C -c --git-dir --work-tree --namespace --config-env --exec-path"),
	"docker": set("-c --context -H --host -l --log-level --config --tlscacert --tlscert --tlskey -f --file " +
		"-p --project-name --profile --env-file --project-directory --ansi --progress --parallel"),
	"kubectl": set("-n --namespace --context --cluster --kubeconfig -s --server --user --as --as-group --token --request-timeout --cache-dir"),
	"npx":     set("-p --package"),
	"npm":     set("--prefix -C -w --workspace --loglevel --registry --userconfig --cache"),
	"pnpm":    set("-C --dir -F --filter --filter-prod --workspace-concurrency --reporter --loglevel --store-dir"),
	"yarn":    set("--cwd --modules-folder --cache-folder"),
	"uv": set("--directory --project --config-file --cache-dir --color -p --python --with --with-editable --with-requirements " +
		"--extra --group --no-group --only-group --package --env-file --index --index-url --default-index"),
	"poetry": set("-C --directory -P --project"),
	"gh":     set("-R --repo"),
	"go":     set("-C"),
	"cargo":  set("--color --config -Z -C --manifest-path"),
	"pulumi": set("-C --cwd -s --stack --color"),
	"grep": set("--after-context --before-context --context --max-count --include --exclude --exclude-from --exclude-dir --label " +
		"--binary-files --directories --devices --regexp --file"),
	"rg": set("--after-context --before-context --context --max-count --glob --iglob --type --type-not --type-add --type-clear --regexp --file " +
		"--replace --encoding --engine --color --colors --sort --sortr --threads --max-depth --max-columns --max-filesize --ignore-file " +
		"--pre --pre-glob --context-separator --field-match-separator --field-context-separator --path-separator"),
}

// TakesValue reports whether an option of a tool takes the next argument as its value.
func TakesValue(tool, option string) bool { return valueOptions[tool][option] }

// nextWord returns the index of the first of a tool's args, from i on, that is neither an
// option nor the value of one. It is past the end when there is none.
func nextWord(tool string, args []string, i int) int {
	for ; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "-") && !(tool == "cargo" && strings.HasPrefix(args[i], "+")) {
			return i
		}
		if valueOptions[tool][args[i]] {
			i++
		}
	}
	return i
}

// Words returns the args of a tool without options and the values of those in valueOptions, so
// that its subcommand comes first: compose, up for docker compose -f dev.yml up.
func Words(tool string, args []string) (words []string) {
	for i := nextWord(tool, args, 0); i < len(args); i = nextWord(tool, args, i+1) {
		words = append(words, args[i])
	}
	return words
}

// ToolIndex returns the index in argv of the tool that a launcher starts: npx, bunx, pnpm,
// yarn, or npm exec in front of a JavaScript tool, python -m in front of a Python module, uv,
// poetry, pipenv, pdm, or hatch run, uvx, and bundle exec. It is 0 without a launcher, and
// when tok has no handler for the tool.
func ToolIndex(argv []string) int {
	at := func(k int) string {
		if k < len(argv) {
			return argv[k]
		}
		return ""
	}
	i := 0
	for {
		name := ProgramName(argv[i])
		word := func(k int) int { return nextWord(name, argv, k) }
		next, known := 0, pyTools
		switch {
		case name == "npx" || name == "bunx":
			next, known = word(i+1), jsTools
		case name == "pnpm" || name == "yarn" || name == "npm":
			next, known = word(i+1), jsTools
			if at(next) == "exec" || at(next) == "dlx" || at(next) == "x" {
				next = word(next + 1)
			} else if name == "npm" {
				return i
			}
		case pythonRe.MatchString(name) && at(i+1) == "-m":
			next = i + 2
		case name == "uv" || name == "poetry" || name == "pipenv" || name == "pdm" || name == "hatch":
			if at(word(i+1)) != "run" {
				return i
			}
			next = word(word(i+1) + 1)
		case name == "uvx":
			next = word(i + 1)
		case name == "bundle" && at(i+1) == "exec":
			next, known = i+2, rbTools
		default:
			return i
		}
		// A launcher may start another one, like uv run python -m pytest.
		if !known[at(next)] && !(pythonRe.MatchString(ProgramName(at(next))) && at(next+1) == "-m" && pyTools[at(next+2)]) {
			return i
		}
		i = next
	}
}

// handled reports whether tok has a handler for a tool with these args.
func handled(tool string, args []string) bool {
	if only := onlySubcommands[tool]; only != nil {
		i := nextWord(tool, args, 0)
		return i < len(args) && only[args[i]]
	}
	return tools[tool] || jsTools[tool] || pyTools[tool] || rbTools[tool]
}

var (
	// serverScript matches the usual names of scripts that run until they are stopped.
	serverScript = regexp.MustCompile(`^(?:(?:[\w.-]+:)*(?:dev|start|serve|watch|preview|storybook)[\w:.-]*|[\w:.-]+-watch)$`)
	// serverPrograms are programs that do the same, unless they are told to do one of oneTime.
	serverPrograms = set("vite nodemon webpack webpack-dev-server ng nx turbo expo astro nuxt nuxi gatsby remix " +
		"react-scripts react-native svelte-kit wrangler tsx ts-node-dev live-server http-server concurrently")
	oneTime = set("build lint test check typecheck generate export")

	findActions = set("-delete -exec -execdir -ok -okdir -fprint -fprint0 -fprintf -fls -printf -print0")

	// powershellOption matches options of the PowerShell commands that ls, curl, wget, and diff
	// stand for on Windows.
	powershellOption = regexp.MustCompile(`(?i)^-(?:force|recurse|filter|name|path|literalpath|file|directory|hidden|include|exclude|` +
		`depth|uri|outfile|method|headers|body|usebasicparsing|erroraction|timeoutsec|contenttype|referenceobject|differenceobject)$`)
)

// leftAlone reports whether a command that tok has a handler for must run without tok. Servers,
// watchers, and followed logs run until they are stopped, but tok prints only once a command
// exits. Commands that start another program print that program's output, which tok would pass
// on unchanged anyway.
func leftAlone(tool string, args []string) bool {
	has := func(options ...string) bool {
		return slices.ContainsFunc(args, func(a string) bool { return slices.Contains(options, a) })
	}
	hasLetter := func(args []string, letter string) bool { // also in a group like -ft
		return slices.ContainsFunc(args, func(a string) bool {
			return len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.Contains(a, letter)
		})
	}
	followsLog := func() bool {
		return has("--follow") || hasLetter(args[slices.Index(args, "logs")+1:], "f")
	}
	if has("--watch", "--watch=true", "--watch=1", "--watchAll", "--watchAll=true", "--watch-only") {
		return true
	}
	words := Words(tool, args)
	at := func(k int) string {
		if k < len(words) {
			return words[k]
		}
		return ""
	}
	switch tool {
	case "docker":
		verb := at(0)
		if verb == "compose" || verb == "container" {
			verb = at(1)
		}
		switch verb {
		case "run", "exec", "attach", "events", "stats", "watch":
			return true
		case "up":
			return !has("-d", "--detach", "--wait")
		case "start":
			return has("-a", "-i", "-ai", "-ia", "--attach", "--interactive")
		case "logs":
			return followsLog()
		}
	case "kubectl":
		switch at(0) {
		case "run", "exec", "attach", "port-forward", "proxy", "edit", "debug":
			return true
		case "logs":
			return followsLog()
		}
		return has("-w")
	case "npm", "pnpm", "yarn":
		if at(0) == "workspace" {
			words = words[min(2, len(words)):]
		} else if at(0) == "workspaces" {
			words = words[1:]
			if at(0) == "foreach" {
				words = words[1:]
			}
		}
		switch at(0) {
		case "exec", "x", "dlx":
			return true
		case "run", "run-script":
			return serverScript.MatchString(at(1))
		}
		return serverScript.MatchString(at(0)) || (serverPrograms[at(0)] && !oneTime[at(1)])
	case "uv":
		return at(0) == "run" || (at(0) == "tool" && at(1) == "run")
	case "bundle":
		return at(0) == "exec"
	case "go":
		return at(0) == "run"
	case "cargo":
		return at(0) == "run" || at(0) == "r" || at(0) == "watch" || at(1) == "dev" || at(1) == "serve" || at(1) == "watch"
	case "gh":
		return at(0) == "codespace" || (at(0) == "run" && at(1) == "watch") || (at(0) == "auth" && at(1) == "login")
	case "prisma":
		return at(0) == "studio"
	case "vitest":
		return at(0) == "watch" || at(0) == "dev" || has("-w", "--ui", "--standalone")
	case "tsc", "mocha", "ruff":
		return has("-w") || (tool == "ruff" && at(0) == "server")
	case "find":
		// The output of these actions is not a list of paths for tok to shorten.
		return slices.ContainsFunc(args, func(a string) bool { return findActions[a] })
	case "curl":
		if hasLetter(args, "N") || has("--no-buffer") {
			return true
		}
	}
	return (tool == "ls" || tool == "curl" || tool == "wget" || tool == "diff") &&
		slices.ContainsFunc(args, powershellOption.MatchString)
}
