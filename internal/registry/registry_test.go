package registry

import "testing"

func TestRewriteCommand(t *testing.T) {
	cases := []struct{ in, kind, rewritten string }{
		// Single commands.
		{"git status", "allow", "tok git status"},
		{"git", "allow", "tok git"},
		{"npm install --save react", "allow", "tok npm install --save react"},
		{"pulumi preview --diff", "allow", "tok pulumi preview --diff"},
		{"pulumi stack", "none", ""}, // only preview/up/destroy are rewritten
		{"go test ./...", "allow", "tok go test ./..."},
		{"rg TODO src", "allow", "tok rg TODO src"},
		{"pip3 list", "allow", "tok pip3 list"},
		{"tok git status", "none", ""}, // already a tok command
		{"whoami", "none", ""},         // no rule
		{"", "none", ""},

		// Package runners stay in place; tok finds the tool behind them.
		{"npx tsc --noEmit", "allow", "tok npx tsc --noEmit"},
		{"npx -y jest --watch=false", "allow", "tok npx -y jest --watch=false"},
		{"bunx vitest run", "allow", "tok bunx vitest run"},
		{"npx playwright test", "allow", "tok npx playwright test"},
		{"next build", "allow", "tok next build"},
		{"npx create-react-app foo", "none", ""},
		{"pnpm exec eslint .", "allow", "tok pnpm exec eslint ."},

		// Python modules and project runners.
		{"python -m pytest -q", "allow", "tok python -m pytest -q"},
		{"python3 -m pip install -r req.txt", "allow", "tok python3 -m pip install -r req.txt"},
		{"poetry run pytest tests/", "allow", "tok poetry run pytest tests/"},
		{"uv run pytest", "allow", "tok uv run pytest"},
		{"uvx ruff check .", "allow", "tok uvx ruff check ."},
		{"python script.py", "none", ""},
		{"poetry run python manage.py migrate", "none", ""},

		// A program typed as a path is recognized by its name and kept as typed.
		{"/mingw64/bin/git status", "allow", "tok /mingw64/bin/git status"},
		{"node_modules/.bin/jest --ci", "allow", "tok node_modules/.bin/jest --ci"},
		{".venv/bin/python -m pytest", "allow", "tok .venv/bin/python -m pytest"},
		{`"C:/Program Files/Git/cmd/git.exe" log -3`, "allow", `tok "C:/Program Files/Git/cmd/git.exe" log -3`},
		{"/usr/local/bin/tok git status", "none", ""},

		// Env assignments and a timeout wrapper stay in front of tok.
		{"CI=1 npm test", "allow", "CI=1 tok npm test"},
		{"NODE_ENV=test FOO='a b' npx jest", "allow", "NODE_ENV=test FOO='a b' tok npx jest"},
		{"timeout 120 go test ./...", "allow", "timeout 120 tok go test ./..."},
		{"timeout -k 5 2m cargo test", "allow", "timeout -k 5 2m tok cargo test"},
		{"PATH=$PATH:/x go test", "none", ""}, // expansion: leave it to the shell

		// Safe trailing pipes and redirects are kept verbatim after the command.
		{"go test ./... 2>&1 | tail -20", "allow", "tok go test ./... 2>&1 | tail -20"},
		{"npm run build 2>&1", "allow", "tok npm run build 2>&1"},
		{"cargo build 2>&1 | tail -n 30", "allow", "tok cargo build 2>&1 | tail -n 30"},
		{"git diff | cat", "allow", "tok git diff | cat"},
		{"npm test < /dev/null", "allow", "tok npm test < /dev/null"},
		{"pytest -x | head -50 | tail -5", "allow", "tok pytest -x | head -50 | tail -5"},

		// 2>/dev/null drops the command's own stderr, so tok is told to drop it too.
		{"git log -1 2>/dev/null", "allow", "tok --no-stderr git log -1 2>/dev/null"},
		{"git status 2> /dev/null | head -5", "allow", "tok --no-stderr git status 2> /dev/null | head -5"},
		{"git status | head -5 2>/dev/null", "allow", "tok git status | head -5 2>/dev/null"}, // head's stderr, not git's

		// `git log | head -N` stops git after N commits; head's output is the same.
		{"git log --oneline | head -20", "allow", "tok git log -n 20 --oneline | head -20"},
		{"git log | head", "allow", "tok git log -n 10 | head"},
		{"git log -5 --stat | head -40", "allow", "tok git log -5 --stat | head -40"},
		{"git log --reverse | head -3", "allow", "tok git log --reverse | head -3"},
		{"git log | tail -5", "allow", "tok git log | tail -5"},

		// tok caps or summarizes listings and fetches, so a head or tail pipe after them
		// would cut tok's summary instead of the real lines: leave them.
		{"find . -name '*.go' | head -5", "none", ""},
		{"find . -name '*.go' | tail -5", "none", ""},
		{"ls -la | tail -3", "none", ""},
		{"curl -s https://example.com | head -20", "none", ""},
		{"curl -s https://example.com | tail -5", "none", ""},
		{"gh pr checks 12 | tail -5", "none", ""},
		{"gh run view 1 --log | head -n -5", "none", ""},
		{"find . -name '*.go' | cat", "allow", "tok find . -name '*.go' | cat"},

		// find actions that delete files, run commands or print their own format stay
		// as they are; plain searches are shortened.
		{"find . -name '*.tmp' -delete", "none", ""},
		{"find . -name '*.go' -exec wc -l {} +", "none", ""},
		{"find . -type f -execdir chmod 644 {} ;", "none", ""},
		{"find . -name '*.go' -printf '%s %p\\n'", "none", ""},
		{"find . -print0", "none", ""},
		{"find . -type f -name '*.go'", "allow", "tok find . -type f -name '*.go'"},
		{"find . -name deleted.txt", "allow", "tok find . -name deleted.txt"},

		// grep and rg get the pipe's line count, so tok keeps the same matches and stops the
		// search where head would. Anything tok can't reproduce exactly is left alone.
		{"grep -rn TODO . | head", "allow", "tok --head 10 grep -rn TODO . | head"},
		{"grep -rn TODO . | head -20", "allow", "tok --head 20 grep -rn TODO . | head -20"},
		{"grep -rn TODO . | head -n 30", "allow", "tok --head 30 grep -rn TODO . | head -n 30"},
		{"grep -rn TODO . | head --lines=5", "allow", "tok --head 5 grep -rn TODO . | head --lines=5"},
		{"rg TODO src | head -5", "allow", "tok --head 5 rg TODO src | head -5"},
		{"grep -rn TODO . 2>/dev/null | head -20", "allow", "tok --no-stderr --head 20 grep -rn TODO . 2>/dev/null | head -20"},
		{"grep -rn TODO . | cat | head -3", "allow", "tok --head 3 grep -rn TODO . | cat | head -3"},
		{"grep -rn TODO . | tail -5", "allow", "tok --tail 5 grep -rn TODO . | tail -5"},
		{"grep -rn TODO . | tail", "allow", "tok --tail 10 grep -rn TODO . | tail"},
		{"grep -rn TODO . | cat", "allow", "tok grep -rn TODO . | cat"},
		{"grep -rn TODO . | head -c 100", "none", ""},
		{"grep -rn TODO . | tail -n +5", "none", ""},
		{"grep -rn TODO . | tail -c 100", "none", ""},
		{"grep -rn TODO . | head -n -5", "none", ""},
		{"grep -rn TODO . | head -20 | tail -5", "none", ""},
		{"grep -rn TODO . | head -0", "none", ""},

		// Other pipes, redirects, and substitutions stay untouched.
		{"git status | grep modified", "none", ""},
		{"git log | tail -f", "none", ""},
		{"npm run build > out.log", "none", ""},
		{"npm run build > /dev/null 2>&1", "none", ""},
		{"git checkout $(git rev-parse HEAD)", "none", ""},
		{`git log foo\| head`, "allow", `tok git log foo\| head`}, // an escaped | is a literal argument, not a pipe

		// Heredocs and here-strings are text: nothing inside them is rewritten.
		{"cat > x.sh <<'EOF'\n( cd a && go vet ./... && go test ./... )\ngit status; npm test\nEOF\nchmod +x x.sh", "none", ""},
		{"git commit -F - <<'EOF'\nFix the parser\nEOF\ngit status", "none", ""},
		{`grep x <<< "a && git status"`, "none", ""},

		// Commands that run until stopped, or print another program's output, are left alone.
		{"npm run dev", "none", ""},
		{"pnpm dev", "none", ""},
		{"npm start", "none", ""},
		{"yarn test:watch", "none", ""},
		{"npm run build", "allow", "tok npm run build"},
		{"jest --watch", "none", ""},
		{"npx jest --watchAll=false", "allow", "tok npx jest --watchAll=false"},
		{"tsc -w", "none", ""},
		{"docker logs -f api", "none", ""},
		{"docker logs api", "allow", "tok docker logs api"},
		{"kubectl get pods -w", "none", ""},
		{"docker compose up", "none", ""},
		{"docker compose up -d", "allow", "tok docker compose up -d"},
		{"docker run --rm alpine echo hi", "none", ""},
		{"go run ./cmd/server", "none", ""},

		// Compound commands - the recognized, safe segments get rewritten.
		{"cd /tmp && ls", "allow", "cd /tmp && tok ls"},
		{"cd api && npm ci && npm run build", "allow", "cd api && tok npm ci && tok npm run build"},
		{"git add -A && git commit -m \"msg\"", "allow", "tok git add -A && tok git commit -m \"msg\""},
		{"mkdir foo; cd foo; npm init -y", "allow", "mkdir foo; cd foo; tok npm init -y"},
		{"npm ci || echo failed", "allow", "tok npm ci || echo failed"},
		{"git status && echo done", "allow", "tok git status && echo done"},
		{"cd web && CI=1 npx vitest run 2>&1 | tail -30", "allow", "cd web && CI=1 tok npx vitest run 2>&1 | tail -30"},

		// A separator or pipe inside quotes is not a split point.
		{"echo \"a && b\" && git status", "allow", "echo \"a && b\" && tok git status"},
		{"git commit -m \"fix | head\"", "allow", "tok git commit -m \"fix | head\""},
		{"git commit -m \"feat(api): add login\"", "allow", "tok git commit -m \"feat(api): add login\""},
		{"git commit -m 'costs $5 (net)'", "allow", "tok git commit -m 'costs $5 (net)'"},
		{"git commit -m \"$(cat msg.txt)\"", "none", ""},
		{"git commit -m \"`date`\"", "none", ""},

		// Escaped characters are literal text, not shell syntax.
		{`grep -n "func A\|type B" x.go`, "allow", `tok grep -n "func A\|type B" x.go`},
		{`grep -rn "advance(\|resolve(" src`, "allow", `tok grep -rn "advance(\|resolve(" src`},
		{`grep a\|b notes.txt`, "allow", `tok grep a\|b notes.txt`},
		{`grep -n "costs \$5" prices.txt`, "allow", `tok grep -n "costs \$5" prices.txt`},
		{`git log --grep="fix\|feat"`, "allow", `tok git log --grep="fix\|feat"`},
		{`grep "\"" f.txt | sort`, "none", ""},   // the escaped quote must not hide the real pipe
		{"git status \\\n  --short", "none", ""}, // a line continuation

		// Nothing recognized in a compound - leave it entirely alone.
		{"cd foo && mkdir bar", "none", ""},

		// A compound where one segment pipes: rewrite the safe one, keep the piped one raw.
		{"npm ci && git log | grep fix", "allow", "tok npm ci && git log | grep fix"},

		// Unbalanced quotes - refuse to touch it.
		{"git status \"", "none", ""},
	}
	for _, c := range cases {
		got := RewriteCommand(c.in)
		if got.Kind != c.kind || got.Rewritten != c.rewritten {
			t.Errorf("RewriteCommand(%q) = {%q, %q}, want {%q, %q}", c.in, got.Kind, got.Rewritten, c.kind, c.rewritten)
		}
	}
}

func TestProgramName(t *testing.T) {
	cases := map[string]string{
		"git":                            "git",
		"/mingw64/bin/git":               "git",
		`"C:/Program Files/Git/git.exe"`: "git",
		`C:\Python312\python.exe`:        "python",
		"node_modules/.bin/tsc":          "tsc",
		"./scripts/build.CMD":            "build",
		".venv/Scripts/pytest.exe":       "pytest",
		"python3.12":                     "python3.12",
	}
	for in, want := range cases {
		if got := ProgramName(in); got != want {
			t.Errorf("ProgramName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExplain(t *testing.T) {
	cases := []struct{ cmd, verdict, program string }{
		{"git status", "rewritten", "git"},
		{"cd app && npm test", "rewritten", "npm"},
		{"tok git log", "tok", "tok"},
		{"git log | grep fix", "shell", "git"},
		{"ls $HOME", "shell", "ls"},
		{"npm run dev", "left-alone", "npm"},
		{"docker logs -f api", "left-alone", "docker"},
		{"python script.py", "no-rule", "python"},
		{"cd x && make build", "no-rule", "make"},
		{"FOO=1 /usr/bin/python3 x.py", "no-rule", "python3"},
		{"echo 'unbalanced", "no-rule", "echo"},
		{"echo '== diff' && git diff", "rewritten", "git"},
		{"for f in *.go; do wc -l $f; done", "shell", "for"},
		{"for f in a b; do echo $f; done; git status", "rewritten", "for"},
	}
	for _, c := range cases {
		v, p := Explain(c.cmd)
		if v != c.verdict || p != c.program {
			t.Errorf("Explain(%q) = %q, %q; want %q, %q", c.cmd, v, p, c.verdict, c.program)
		}
	}
}

func TestLeadingProgram(t *testing.T) {
	for cmd, want := range map[string]string{
		"git status":                        "git",
		"  npm\tci":                         "npm",
		"make\ngit push":                    "make",
		"TOKEN=abc git push":                "git",
		"A=1 TOKEN='a b' timeout 5 npm ci":  "npm",
		"/home/me/bin/deploy.sh --prod":     "deploy.sh",
		`"C:/Program Files/Git/git.exe" st`: "git",
		"TOKEN=$(cat key) git push":         "?",
		"TOKEN=$(cat my key) git push":      "?",
		"TOKEN=abc":                         "?",
		"$RUN me":                           "?",
		"":                                  "?",
	} {
		if got := LeadingProgram(cmd); got != want {
			t.Errorf("LeadingProgram(%q) = %q, want %q", cmd, got, want)
		}
	}
}
