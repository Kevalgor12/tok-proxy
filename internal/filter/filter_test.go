package filter

import (
	"strings"
	"testing"

	"github.com/Kevalgor12/tok-proxy/internal/config"
)

func TestLangFromPath(t *testing.T) {
	cases := map[string]string{
		"main.go": "go", "app.tsx": "tsx", "x.mjs": "js", "y.PY": "py", "noext": "", "a.unknown": "",
	}
	for in, want := range cases {
		if got := LangFromPath(in); got != want {
			t.Errorf("LangFromPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFilterCodeMinimalStripsComments(t *testing.T) {
	src := "// header\nfunc f() {} // trailing\n/* block */\nx := 1\n"
	out := FilterCode(src, "go", config.FilterMinimal)
	if strings.Contains(out, "header") || strings.Contains(out, "trailing") || strings.Contains(out, "block") {
		t.Errorf("comments not stripped:\n%s", out)
	}
	if !strings.Contains(out, "x := 1") {
		t.Errorf("code dropped:\n%s", out)
	}
}

func TestFilterCodeNoneIsIdentity(t *testing.T) {
	src := "// keep me\nx := 1\n"
	if FilterCode(src, "go", config.FilterNone) != src {
		t.Error("FilterNone should return source unchanged")
	}
}

// The // inside a string literal must not be treated as a comment.
func TestFilterCodeStringAware(t *testing.T) {
	src := `url := "http://example.com" // real comment`
	out := FilterCode(src, "go", config.FilterMinimal)
	if !strings.Contains(out, `"http://example.com"`) {
		t.Errorf("string with // was corrupted:\n%s", out)
	}
	if strings.Contains(out, "real comment") {
		t.Errorf("trailing comment not stripped:\n%s", out)
	}
}

func TestDeduplicateLines(t *testing.T) {
	out := DeduplicateLines("error: boom\nerror: boom\nerror: boom\nok\n")
	if !strings.Contains(out, "error: boom (×3)") {
		t.Errorf("expected a ×3 count, got:\n%s", out)
	}
	if !strings.Contains(out, "ok") {
		t.Errorf("unique line dropped:\n%s", out)
	}
}

func TestSmartSummary(t *testing.T) {
	for _, c := range []struct{ lang, in, want string }{
		{"ts", "import a from 'a'\nexport async function f() {}\nexport { a }\nexport * from './b'\nconst total = (1 + 2) * 3\nexport const g = async (x: number): Promise<void> => {}\n",
			"Node module: 4 exports, 2 async functions, 1 imports\n2 functions, 6 lines"},
		{"js", "const a = require('a')\nmodule.exports = { a }\nexports.b = x => x\n", "Node module: 2 exports, 0 async functions, 1 imports\n1 functions, 3 lines"},
		{"py", "from . import a\nfrom .b import c\nimport os\n", "Python module: 0 classes, 0 functions, 3 imports\n3 lines total"},
		{"tsx", "export default function App({ a }: Props) {\n  const [x] = useState(1)\n  return <p>{a}</p>\n}\n", "React file: 1 exports, 1 hooks, 0 imports\n1 functions, 4 lines"},
		{"ts", "// function a() {}\ntype F = (a: string) => void\nexport class A {\n  constructor(private x: B) {}\n  async load(id: string): Promise<void> {\n    if (id) {\n    }\n  }\n}\n",
			"Module with 1 classes, 0 interfaces, 0 imports\n2 functions (1 async), 9 lines"},
	} {
		if got := SmartSummary(c.in, c.lang); got != c.want {
			t.Errorf("%s:\n%s\nwant\n%s", c.lang, got, c.want)
		}
	}
}
