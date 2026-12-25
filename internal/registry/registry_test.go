package registry

import (
	"slices"
	"testing"
)

// An empty want means that the command stays as it is.
func TestRewrite(t *testing.T) {
	cases := []struct{ in, want string }{
		// Single commands.
		{"git status", "tok git status"},
		{"git", "tok git"},
		{"npm install --save react", "tok npm install --save react"},
		{"pulumi preview --diff", "tok pulumi preview --diff"},
		{"pulumi stack", ""}, // only preview/up/destroy are rewritten
		{"go test ./...", "tok go test ./..."},
		{"rg TODO src", "tok rg TODO src"},
		{"pip3 list", "tok pip3 list"},
		{"tok git status", ""}, // already a tok command
		{"whoami", ""},         // no rule
		{"", ""},

		// Package runners stay in place; tok finds the tool behind them.
		{"npx tsc --noEmit", "tok npx tsc --noEmit"},
		{"npx -y jest --watch=false", "tok npx -y jest --watch=false"},
		{"bunx vitest run", "tok bunx vitest run"},
		{"npx playwright test", "tok npx playwright test"},
		{"next build", "tok next build"},
		{"npx create-react-app foo", ""},
		{"pnpm exec eslint .", "tok pnpm exec eslint ."},

		// Python modules and project runners.
		{"python -m pytest -q", "tok python -m pytest -q"},
		{"python3 -m pip install -r req.txt", "tok python3 -m pip install -r req.txt"},
		{"poetry run pytest tests/", "tok poetry run pytest tests/"},
		{"uv run pytest", "tok uv run pytest"},
		{"uvx ruff check .", "tok uvx ruff check ."},
		{"python script.py", ""},
		{"poetry run python manage.py migrate", ""},

		// A program typed as a path is recognized by its name and kept as typed.
		{"/mingw64/bin/git status", "tok /mingw64/bin/git status"},
		{"node_modules/.bin/jest --ci", "tok node_modules/.bin/jest --ci"},
		{".venv/bin/python -m pytest", "tok .venv/bin/python -m pytest"},
		{`"C:/Program Files/Git/cmd/git.exe" log -3`, `tok "C:/Program Files/Git/cmd/git.exe" log -3`},
		{"/usr/local/bin/tok git status", ""},

		// Env assignments and a timeout wrapper stay in front of tok.
		{"CI=1 npm test", "CI=1 tok npm test"},
		{"NODE_ENV=test FOO='a b' npx jest", "NODE_ENV=test FOO='a b' tok npx jest"},
		{"timeout 120 go test ./...", "timeout 120 tok go test ./..."},
		{"timeout -k 5 2m cargo test", "timeout -k 5 2m tok cargo test"},
		{"PATH=$PATH:/x go test", ""}, // expansion: leave it to the shell
		{"PATH=/usr/bin git status", ""},
		{"export PATH=/opt/a && git status", ""}, // the shell may not find tok then
		{"export PATH=\"$PATH:/opt/a\" && git status", "export PATH=\"$PATH:/opt/a\" && tok git status"},

		// Safe trailing pipes and redirects are kept verbatim after the command.
		{"go test ./... 2>&1 | tail -20", "tok go test ./... 2>&1 | tail -20"},
		{"npm run build 2>&1", "tok npm run build 2>&1"},
		{"cargo build 2>&1 | tail -n 30", "tok cargo build 2>&1 | tail -n 30"},
		{"git diff | cat", "tok git diff | cat"},
		{"npm test < /dev/null", "tok npm test < /dev/null"},
		{"pytest -x | head -50 | tail -5", "tok pytest -x | head -50 | tail -5"},

		// 2>/dev/null drops the command's own stderr, so tok is told to drop it too.
		{"git log -1 2>/dev/null", "tok --no-stderr git log -1 2>/dev/null"},
		{"git status 2> /dev/null | head -5", "tok --no-stderr git status 2> /dev/null | head -5"},
		{"git status 2>/dev/null 2>&1", "tok git status 2>/dev/null 2>&1"},
		{"git status 2>&1 2>/dev/null", "tok --no-stderr git status 2>&1 2>/dev/null"},
		{"git status | head -5 2>/dev/null", "tok git status | head -5 2>/dev/null"}, // head's stderr, not git's

		// `git log | head -N` stops git after N commits; head's output is the same.
		{"git log --oneline | head -20", "tok git log -n 20 --oneline | head -20"},
		{"git log | head", "tok git log -n 10 | head"},
		{"git log -5 --stat | head -40", "tok git log -5 --stat | head -40"},
		{"git log --reverse | head -3", "tok git log --reverse | head -3"},
		{"git log | head -20", "tok git log -n 20 | head -20"},
		{"git diff | cat", "tok git diff | cat"},
		{"git push 2>&1 | tail -5", "tok git push 2>&1 | tail -5"},

		// Lines that tok may have moved or left out.
		{"git log | tail -5", ""},
		{"git show HEAD:a.txt | tail -100", ""},
		{"git show HEAD:a.txt | head -200", ""},
		{"git diff A B -- f | tail -n +5", ""},
		{"git status | tail -n +2", ""},
		{"git push 2>&1 | tail -80", ""},
		{"git status | head -5 | tail -1", ""},
		{"diff -u a b | tail -n +3", ""},
		{"npm test | tail -n +3", ""},
		{"npm test | head -c 200", ""},

		// The shell's own function, not the program.
		{"npm() { echo \"would run npm $*\"; }; npm publish", ""},
		{"function git { echo no; }; git status", ""},
		{"cd a && git () { echo no; }; git status", ""},
		{"grep -rn 'main()' . && git status", "tok grep -rn 'main()' . && tok git status"},
		{"git commit -m \"fix a(); b()\"", "tok git commit -m \"fix a(); b()\""},
		// With a format of its own, a commit may print no line at all.
		{"git log --format= --name-only | head -10", "tok git log --format= --name-only | head -10"},
		{"git log --pretty=%b | head", "tok git log --pretty=%b | head"},

		// tok caps or summarizes listings and fetches, so a head or tail pipe after them
		// would cut tok's summary instead of the real lines: leave them.
		{"find . -name '*.go' | head -5", ""},
		{"find . -name '*.go' | tail -5", ""},
		{"ls -la | tail -3", ""},
		{"curl -s https://example.com | head -20", ""},
		{"curl -s https://example.com | tail -5", ""},
		{"gh pr checks 12 | tail -5", ""},
		{"gh run view 1 --log | head -n -5", ""},
		{"docker ps | head -5", ""},
		{"docker logs web 2>&1 | tail -50", ""},
		{"kubectl get pods | tail -3", ""},
		{"find . -name '*.go' | cat", "tok find . -name '*.go' | cat"},

		// find actions that delete files, run commands or print their own format stay
		// as they are; plain searches are shortened.
		{"find . -name '*.tmp' -delete", ""},
		{"find . -name '*.go' -exec wc -l {} +", ""},
		{"find . -type f -execdir chmod 644 {} ;", ""},
		{"find . -name '*.go' -printf '%s %p\\n'", ""},
		{"find . -print0", ""},
		{"find . -type f -name '*.go'", "tok find . -type f -name '*.go'"},
		{"find . -name deleted.txt", "tok find . -name deleted.txt"},

		// grep and rg get the pipe's line count, so tok keeps the same matches and stops the
		// search where head would. Anything tok can't reproduce exactly is left alone.
		{"grep -rn TODO . | head", "tok --head 10 grep -rn TODO . | head"},
		{"grep -rn TODO . | head -20", "tok --head 20 grep -rn TODO . | head -20"},
		{"grep -rn TODO . | head -n 30", "tok --head 30 grep -rn TODO . | head -n 30"},
		{"grep -rn TODO . | head --lines=5", "tok --head 5 grep -rn TODO . | head --lines=5"},
		{"rg TODO src | head -5", "tok --head 5 rg TODO src | head -5"},
		{"grep -rn TODO . 2>/dev/null | head -20", "tok --no-stderr --head 20 grep -rn TODO . 2>/dev/null | head -20"},
		{"grep -rn TODO . | cat | head -3", "tok --head 3 grep -rn TODO . | cat | head -3"},
		{"grep -rn TODO . | tail -5", "tok --tail 5 grep -rn TODO . | tail -5"},
		{"grep -rn TODO . | tail", "tok --tail 10 grep -rn TODO . | tail"},
		{"grep -rn TODO . | cat", "tok grep -rn TODO . | cat"},
		{"grep -rn TODO . | head -c 100", ""},
		{"grep -rn TODO . | tail -n +5", ""},
		{"grep -rn TODO . | tail -c 100", ""},
		{"grep -rn TODO . | head -n -5", ""},
		{"grep -rn TODO . | head -20 | tail -5", ""},
		{"grep -rn TODO . | head -0", ""},
		{"grep -rn TODO . | head --lines -5", ""},
		{"grep -rn TODO . | head -n 5k", ""},
		{"grep -rn TODO . | head -q -n 5", "tok --head 5 grep -rn TODO . | head -q -n 5"},

		// Other pipes, redirects, and substitutions stay untouched.
		{"git status | grep modified", ""},
		{"git log | tail -f", ""},
		{"npm run build > out.log", ""},
		{"npm run build > /dev/null 2>&1", ""},
		{"git checkout $(git rev-parse HEAD)", ""},
		{`git log foo\| head`, `tok git log foo\| head`}, // an escaped | is a literal argument, not a pipe

		// Heredocs and here-strings are text: nothing inside them is rewritten.
		{"cat > x.sh <<'EOF'\n( cd a && go vet ./... && go test ./... )\ngit status; npm test\nEOF\nchmod +x x.sh", ""},
		{"git commit -F - <<'EOF'\nFix the parser\nEOF\ngit status", ""},
		{`grep x <<< "a && git status"`, ""},

		// Commands that run until stopped, or print another program's output, are left alone.
		{"npm run dev", ""},
		{"pnpm dev", ""},
		{"npm start", ""},
		{"yarn test:watch", ""},
		{"npm run build", "tok npm run build"},
		{"jest --watch", ""},
		{"npx jest --watchAll=false", "tok npx jest --watchAll=false"},
		{"tsc -w", ""},
		{"docker logs -f api", ""},
		{"docker logs api", "tok docker logs api"},
		{"kubectl get pods -w", ""},
		{"docker compose up", ""},
		{"docker compose up -d", "tok docker compose up -d"},
		{"docker run --rm alpine echo hi", ""},
		{"go run ./cmd/server", ""},

		// Compound commands - the recognized, safe segments get rewritten.
		{"cd /tmp && ls", "cd /tmp && tok ls"},
		{"cd api && npm ci && npm run build", "cd api && tok npm ci && tok npm run build"},
		{"git add -A && git commit -m \"msg\"", "tok git add -A && tok git commit -m \"msg\""},
		{"mkdir foo; cd foo; npm init -y", "mkdir foo; cd foo; tok npm init -y"},
		{"npm ci || echo failed", "tok npm ci || echo failed"},
		{"git status && echo done", "tok git status && echo done"},
		{"cd web && CI=1 npx vitest run 2>&1 | tail -30", "cd web && CI=1 tok npx vitest run 2>&1 | tail -30"},

		// A separator or pipe inside quotes is not a split point.
		{"echo \"a && b\" && git status", "echo \"a && b\" && tok git status"},
		{"git commit -m \"fix | head\"", "tok git commit -m \"fix | head\""},
		{"git commit -m \"feat(api): add login\"", "tok git commit -m \"feat(api): add login\""},
		{"git commit -m 'costs $5 (net)'", "tok git commit -m 'costs $5 (net)'"},
		{"git commit -m \"$(cat msg.txt)\"", ""},
		{"git commit -m \"`date`\"", ""},

		// Escaped characters are literal text, not shell syntax.
		{`grep -n "func A\|type B" x.go`, `tok grep -n "func A\|type B" x.go`},
		{`grep -rn "advance(\|resolve(" src`, `tok grep -rn "advance(\|resolve(" src`},
		{`grep a\|b notes.txt`, `tok grep a\|b notes.txt`},
		{`grep -n "costs \$5" prices.txt`, `tok grep -n "costs \$5" prices.txt`},
		{`git log --grep="fix\|feat"`, `tok git log --grep="fix\|feat"`},
		{`grep "\"" f.txt | sort`, ""},   // the escaped quote must not hide the real pipe
		{"git status \\\n  --short", ""}, // a line continuation

		// Nothing recognized in a compound - leave it entirely alone.
		{"cd foo && mkdir bar", ""},

		// A compound where one segment pipes: rewrite the safe one, keep the piped one raw.
		{"npm ci && git log | grep fix", "tok npm ci && git log | grep fix"},

		// Unbalanced quotes - refuse to touch it.
		{"git status \"", ""},
	}
	for _, c := range cases {
		if got, _ := Rewrite(c.in, Options{}); got != c.want {
			t.Errorf("Rewrite(%q) = %q, want %q", c.in, got, c.want)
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
		{"echo 'unbalanced", "shell", "echo"},
		{`D="C:/work/client"; node a.js "$D"`, "no-rule", "node"},
		{`D="C:/work/client"`, "no-rule", ""},
		{"echo '== diff' && git diff", "rewritten", "git"},
		{"for f in *.go; do wc -l $f; done", "shell", "for"},
		{"for f in a b; do echo $f; done; git status", "rewritten", "for"},
	}
	for _, c := range cases {
		v, p := Explain(c.cmd, nil)
		if v != c.verdict || p != c.program {
			t.Errorf("Explain(%q) = %q, %q; want %q, %q", c.cmd, v, p, c.verdict, c.program)
		}
	}
	for cmd, want := range map[string]string{"git log": "excluded", "npx jest": "excluded", "git log && ls": "rewritten", "ls | wc -l": "shell"} {
		if v, _ := Explain(cmd, []string{"git", "jest"}); v != want {
			t.Errorf("without git and jest, Explain(%q) = %q, want %q", cmd, v, want)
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
		`DIR="C:/work/client"`:              "?",
		"DIR+=:/work/client":                "?",
		"$RUN me":                           "?",
		"":                                  "?",
	} {
		if got := LeadingProgram(cmd); got != want {
			t.Errorf("LeadingProgram(%q) = %q, want %q", cmd, got, want)
		}
	}
}

// Commands inside a group are left alone: the group's output may go to a file, a variable, or
// another program, and its input may come from one.
func TestRewriteLeavesGroupsAlone(t *testing.T) {
	for _, cmd := range []string{
		"{ echo '# backup'; git diff; } > ../p.patch",
		"SHA=$(cd . && git fetch -q && git rev-parse --short HEAD)",
		"echo \"$(cd x && git status)\"",
		"echo `cd x && git status`",
		"for i in 1 2; do echo $i; git diff; done | wc -l",
		"while read -r l; do echo; git log -1; done < list",
		"if true; then echo; git status; fi > out",
		"{ read -r h; grep foo; } < list",
		"( cd a && go vet ./... )",
		"f() { echo; git status; }",
		"function f { echo; git status; }",
		"case $x in a) git status;; b) ls;; esac",
		"exec > out.txt; git diff",
		"[[ $x == a && ls != b ]]",
		"echo \"$(printf %s \"one && ls two\")\"",
		"echo hi\nif true; then git status; fi > out",
	} {
		if got, ok := Rewrite(cmd, Options{}); ok {
			t.Errorf("Rewrite(%q) = %q, want it left alone", cmd, got)
		}
	}
	for cmd, want := range map[string]string{
		"{ echo a; } > f; git status":              "{ echo a; } > f; tok git status",
		"for f in a b; do echo $f; done; git diff": "for f in a b; do echo $f; done; tok git diff",
		"if true; then echo; fi && ls":             "if true; then echo; fi && tok ls",
		"X=$(date); git status":                    "X=$(date); tok git status",
		"echo 'if { for' && git status":            "echo 'if { for' && tok git status",
	} {
		if got, _ := Rewrite(cmd, Options{}); got != want {
			t.Errorf("Rewrite(%q) = %q, want %q", cmd, got, want)
		}
	}
}

func TestRewriteComments(t *testing.T) {
	for cmd, want := range map[string]string{
		"cd web; # then install;\nnpm ci": "", // on the same line as the comment, npm ci would never run
		"git status # and; then":          "",
		"git log # x | head":              "",
		"cd web;\nnpm ci":                 "cd web;\ntok npm ci",
		"cd web &&\n  npm ci":             "cd web &&\n  tok npm ci",
		"git log --grep=#12":              "tok git log --grep=#12",
	} {
		if got, _ := Rewrite(cmd, Options{}); got != want {
			t.Errorf("Rewrite(%q) = %q, want %q", cmd, got, want)
		}
	}
}

func TestRewriteLeavesLongRunningCommandsAlone(t *testing.T) {
	for _, cmd := range []string{
		"docker compose -f dev.yml up", "docker compose watch", "docker logs -ft api", "docker --context x logs --follow api",
		"docker compose -f dev.yml logs -f", "docker container exec -it api sh", "docker compose run web sh", "docker start -a api",
		"kubectl port-forward svc/x 80", "kubectl -n prod exec -it web -- sh", "kubectl logs web -f", "kubectl -n prod get pods -w",
		"npm --prefix web run dev", "npm run -w web dev", "npm run start:prod", "npm exec vite", "npm x -- vite",
		"pnpm --filter web dev", "pnpm exec vite", "pnpm nodemon src/a.js", "pnpm turbo dev", "yarn workspace web dev", "yarn vite",
		"npx vitest --ui", "npx vitest watch", "npx vitest dev", "npx prisma studio", "npx tsc -b -w",
		"uv run uvicorn app:app", "uv run python x.py", "uv tool run black .", "bundle exec rails s", "gh run watch 12",
		"cargo tauri dev", "cargo +nightly run", "go -C api run .", "curl -sN https://x.dev/events", "gh pr checks 1 --watch",
		"ls -Force -Name", "curl -Uri https://x.dev -OutFile a.zip",
	} {
		if got, ok := Rewrite(cmd, Options{}); ok {
			t.Errorf("Rewrite(%q) = %q, want it left alone", cmd, got)
		}
	}
	for _, cmd := range []string{
		"docker compose -f dev.yml up -d", "docker compose -f dev.yml logs api", "docker compose ps", "kubectl -n prod get pods",
		"npm --prefix web run build", "pnpm --filter web build", "pnpm --filter web exec jest", "yarn workspace web test", "yarn vite build",
		"npx vitest run", "npx -p typescript tsc", "uv pip list", "uv run --with x pytest -q", "bundle exec rspec", "bundle install", "gh run list",
		"cargo +nightly build", "curl -s https://x.dev", "ls -Ra", "terraform -chdir=infra plan",
	} {
		if got, _ := Rewrite(cmd, Options{}); got != "tok "+cmd {
			t.Errorf("Rewrite(%q) = %q, want tok in front", cmd, got)
		}
	}
}

// Git Bash hands a Windows program other arguments than its own grep, find, ls, and diff.
func TestRewriteInGitBash(t *testing.T) {
	defer func(v bool) { onWindows = v }(onWindows)
	changed := []string{
		"grep -rn '/api/users' src", "grep -rn \"@/components/ui\" src", "grep -rn '</div>' .", "grep -n '^/x' f", "grep -rn '// TODO' .",
		"grep -rn --include=/x y .", "grep -rn '(/a)' .", "diff /dev/null a.txt", "ls /etc", "grep -f /c/a:/c/b x", "find . -path /api",
		"grep -rn /tmp/x src", "grep -A 3 -rn /etc/a src", "grep -rnA 3 /a src", "grep --max-count 2 /a src", "grep -- /a src", "grep -rn -e /a src",
		"grep -rn 'a/b:/c' src",
	}
	same := []string{
		"grep -rn TODO /c/Users/me/src", "grep -rn 'a/b' src", "grep -rn 'https://x.dev/a' src", "grep -rn -m 3 TODO /c/a", "grep -rn 'key:/a/b' src", "ls C:/Work", "ls /e/Work", "ls /tmp/x", "find ./src -name '*.ts'",
		"grep -rn x --include='*/a' 'app/(auth)/page.tsx' 'src/[id]/x'", "find . -path '*/node_modules/*'", "git log -- /x", "rg '/api' src", "diff ../a ./b",
	}
	for _, onWindows = range []bool{true, false} {
		for _, cmd := range changed {
			if _, ok := Rewrite(cmd, Options{}); ok == onWindows {
				t.Errorf("on Windows %v: rewriting %q is %v", onWindows, cmd, ok)
			}
		}
		for _, cmd := range same {
			if got, _ := Rewrite(cmd, Options{}); got != "tok "+cmd {
				t.Errorf("on Windows %v: Rewrite(%q) = %q, want tok in front", onWindows, cmd, got)
			}
		}
	}
}

func TestRewriteOptions(t *testing.T) {
	if got, _ := Rewrite("git diff | head -3 && ls", Options{NoCache: true}); got != "tok --no-cache git diff | head -3 && tok --no-cache ls" {
		t.Errorf("without the cache = %q", got)
	}
	unfit := func(program string, args []string) bool {
		return program == "docker" || program == "npx" || program == "./bin/jest" || slices.Contains(args, "a\nb")
	}
	for cmd, want := range map[string]string{
		"docker ps && git status": "docker ps && tok git status", // docker may be an alias
		"npx jest":                "",
		"/usr/bin/docker ps":      "tok /usr/bin/docker ps",
		"\"./bin/jest\" --ci":     "",
		"npm test -- 'a\nb'":      "",
	} {
		if got, _ := Rewrite(cmd, Options{Unfit: unfit}); got != want {
			t.Errorf("Rewrite(%q) = %q, want %q", cmd, got, want)
		}
	}

	for cmd, want := range map[string]string{
		"git status":                      "",
		"/usr/bin/git status && ls":       "/usr/bin/git status && tok ls",
		"npx jest && npx eslint .":        "npx jest && tok npx eslint .",
		"python -m pytest && pytest":      "python -m pytest && tok pytest",
		"pnpm exec eslint . && pnpm test": "tok pnpm exec eslint . && tok pnpm test",
	} {
		if got, _ := Rewrite(cmd, Options{Excluded: []string{"git", "jest", "python"}}); got != want {
			t.Errorf("without git, jest, and python, Rewrite(%q) = %q, want %q", cmd, got, want)
		}
	}

	// A marker needs a line whose output Claude Code surely shows in full.
	for cmd, want := range map[string]string{
		"git diff":                          "tok git diff",
		"cd a && git diff":                  "cd a && tok git diff",
		"X=1; export Y=2; echo a; git diff": "X=1; export Y=2; echo a; tok git diff",
		"cd $(git rev-parse --show-toplevel) && git diff": "cd $(git rev-parse --show-toplevel) && tok git diff",
		"git diff; echo done":                             "tok git diff; echo done",
		"git diff && ls":                                  "tok --no-cache git diff && tok --no-cache ls",
		"make && git diff":                                "make && tok --no-cache git diff",
		"echo $(cat a) && git diff":                       "echo $(cat a) && tok --no-cache git diff",
		"echo a\ncat b; git diff":                         "echo a\ncat b; tok --no-cache git diff",
		"for f in a b; do echo; done; git diff":           "for f in a b; do echo; done; tok --no-cache git diff",
		"tok git diff && tok ls":                          "tok --no-cache git diff && tok --no-cache ls",
	} {
		if got, _ := Rewrite(cmd, Options{Markers: true}); got != want {
			t.Errorf("with markers, Rewrite(%q) = %q, want %q", cmd, got, want)
		}
	}

	// The exit code of a line is that of its last command.
	for cmd, want := range map[string]string{
		"grep x f":                   "tok --exit-zero grep x f",
		"cd a && rg x;":              "cd a && tok --exit-zero rg x;",
		"find . -name a 2>/dev/null": "tok --no-stderr --exit-zero find . -name a 2>/dev/null",
		"diff a b 2>&1":              "tok --exit-zero diff a b 2>&1",
		"git -C a diff --stat":       "tok --exit-zero git -C a diff --stat",
		"git grep x":                 "tok --exit-zero git grep x",
		"grep x f || echo none":      "tok grep x f || echo none",
		"grep x f && git status":     "tok grep x f && tok git status",
		"grep x f | head -5":         "tok --head 5 grep x f | head -5",
		"git status":                 "tok git status",
		"npm test":                   "tok npm test",
		"grep x f; diff a b":         "tok grep x f; tok --exit-zero diff a b",
	} {
		if got, _ := Rewrite(cmd, Options{ExitZero: true}); got != want {
			t.Errorf("with ExitZero, Rewrite(%q) = %q, want %q", cmd, got, want)
		}
	}

	// A command that runs tok already changes only where a marker for the reader makes no sense.
	for _, c := range []struct {
		cmd  string
		opts Options
		want string
	}{
		{"tok git status", Options{Markers: true}, ""},
		{"tok git status", Options{Markers: true, NoCache: true}, "tok --no-cache git status"},
		{"CI=1 timeout 5 tok -u git status", Options{Markers: true, NoCache: true}, "CI=1 timeout 5 tok --no-cache -u git status"},
		{"tok -u --no-cache git status", Options{Markers: true, NoCache: true}, ""},
		{"tok git diff > a.txt", Options{Markers: true}, "tok --no-cache git diff > a.txt"},
		{"tok git diff > a.txt", Options{NoCache: true}, ""}, // a guard would block what it suggests
	} {
		if got, _ := Rewrite(c.cmd, c.opts); got != c.want {
			t.Errorf("Rewrite(%q, %+v) = %q, want %q", c.cmd, c.opts, got, c.want)
		}
	}
}

func TestToolIndex(t *testing.T) {
	for cmd, want := range map[string]int{
		"git status":                      0,
		"npx jest --ci":                   1,
		"npx -y jest":                     2,
		"npx create-app":                  0,
		"pnpm --filter web exec vitest":   4,
		"yarn jest":                       1,
		"npm jest":                        0,
		"npm exec -- eslint .":            3,
		"python -m pytest":                2,
		"python -m http.server":           0,
		"uv run python -m pytest":         4,
		"poetry run ruff check":           2,
		"uv run python x.py":              0,
		"uvx ruff":                        1,
		"bundle exec rspec":               2,
		"node_modules/.bin/jest":          0,
		"uv":                              0,
		"/usr/bin/python3 -m pip install": 2,
	} {
		if got := ToolIndex(arguments(cmd)); got != want {
			t.Errorf("ToolIndex(%q) = %d, want %d", cmd, got, want)
		}
	}
}
