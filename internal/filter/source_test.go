package filter

import (
	"strings"
	"testing"

	"github.com/Kevalgor12/tok-proxy/internal/config"
)

// Only comments go. What looks like one in a string, a regular expression, or a file that tok
// can't read for certain stays.
func TestFilterCodeKeepsTheCode(t *testing.T) {
	for _, c := range []struct{ lang, in, want string }{
		{"go", "// a\nx := \"// no\" // yes\n\n\n\n/* b\n c */\ny := 1\n", "x := \"// no\"\n\ny := 1\n"},
		{"go", "//go:build linux\n\n// doc\npackage a\n", "//go:build linux\n\npackage a\n"},
		{"go", "s := `a\n// not a comment\n\n\n\\`\nr := '\"' // c\n", "s := `a\n// not a comment\n\n\n\\`\nr := '\"'\n"},
		{"go", "/*\n#include <a.h>\n*/\nimport \"C\"\n", "/*\n#include <a.h>\n*/\nimport \"C\"\n"},
		{"c", "#include <a.h> /* x */\nint/* y */a; // z\r\nint b;\r\n", "#include <a.h>\nint a;\nint b;\n"},
		{"js", "const re = /[/*]\"/g; // c\nconst u = `http://${a ? `//${b}` : \"}\"}/*`; /* d */\n", "const re = /[/*]\"/g;\nconst u = `http://${a ? `//${b}` : \"}\"}/*`;\n"},
		{"js", "const half = a / 2; // c\nreturn /'/.test(x) // d\n", "const half = a / 2;\nreturn /'/.test(x)\n"},
		{"c", "#define W 80 /* cols\n on screen */\n#define H 25\n", "#define W 80\n#define H 25\n"},
		{"js", "const a = 1 /* one\n two */\nconst b = 2\n", "const a = 1\nconst b = 2\n"},
		{"tsx", "<p>Don't {/* c */} http://x.dev</p>\n", "<p>Don't {} http://x.dev</p>\n"},
		{"js", "// c\nreturn <p>Docs at https://x.dev/a and /* more */ don't</p>; // d\n", "return <p>Docs at https://x.dev/a and /* more */ don't</p>;\n"},
		{"tsx", "const x = (\n  <span title='a\nb' /* c */ on={() => <b/>}>{a} // {b}</span> // c\n);\n", "const x = (\n  <span title='a\nb'  on={() => <b/>}>{a} // {b}</span>\n);\n"},
		{"tsx", "const f = <T,>(a: T) => a < 1; // c\nconst x = cond && <><A b=\"//\"/> // {/* d */}</>;\n", "const f = <T,>(a: T) => a < 1;\nconst x = cond && <><A b=\"//\"/> // {}</>;\n"},
		{"tsx", "const x = <Table<Row> a={1}>// a</Table>; // c\n", "const x = <Table<Row> a={1}>// a</Table>; // c\n"},
		{"jsx", "if (a < b) { x = a / 2; } // c\n", "if (a < b) { x = a / 2; }\n"},
		{"rs", "/* a /* b */ c */\nlet s = br#\"say \" // x\"#; // d\n", "let s = br#\"say \" // x\"#;\n"},
		{"c", "auto s = R\"(say \" // kept)\"; // c\n", "auto s = R\"(say \" // kept)\"; // c\n"},
		{"rb", "a.gsub(/\"/, '') # c\nputs \"Hello #{n}\" # d\nb = x / 2 # e\nreturn if /'/ =~ c # f\n", "a.gsub(/\"/, '')\nputs \"Hello #{n}\"\nb = x / 2\nreturn if /'/ =~ c\n"},
		{"rb", "n.sub(/ #.*$/, '') # c\n", "n.sub(/ #.*$/, '')\n"},
		{"rb", "a.split /'/ # c\n", "a.split /'/ # c\n"},
		{"rb", "a = \"#{x ? \"b\" : \"c # d\"}\"\n", "a = \"#{x ? \"b\" : \"c # d\"}\"\n"},
		{"tsx", "// c\nconst a = <a href=\"http://x.dev\">http://x.dev</a>;\n", "const a = <a href=\"http://x.dev\">http://x.dev</a>;\n"},
		{"ts", "// @ts-ignore\nfoo(); // gone\n", "// @ts-ignore\nfoo();\n"},
		{"rs", "fn f<'a>(x: &'a str) -> char { '\"' } // c\nlet s = r#\"a \" // b\"#; // d\n", "fn f<'a>(x: &'a str) -> char { '\"' }\nlet s = r#\"a \" // b\"#;\n"},
		{"java", "String s = \"\"\"\n  // text\n  \"\"\"; // c\n", "String s = \"\"\"\n  // text\n  \"\"\";\n"},
		{"cs", "var p = @\"C:\\\"; // c\n", "var p = @\"C:\\\"; // c\n"},
		{"py", "#!/usr/bin/env python\nx = '#fff' # c\n# d\ns = \"\"\"\n# text\n\"\"\"\n", "#!/usr/bin/env python\nx = '#fff'\ns = \"\"\"\n# text\n\"\"\"\n"},
		{"rb", "a = \"#{b}\" # c\n", "a = \"#{b}\"\n"},
		{"rb", "a = <<~X\n  # text\nX\n", "a = <<~X\n  # text\nX\n"},
		{"rb", "a = <<~sql\n  # text\nsql\n", "a = <<~sql\n  # text\nsql\n"},
		{"rb", "a = %s(x # y) # c\n", "a = %s(x # y) # c\n"},
		{"cs", "var u = $\"{(s ? \"https://\" : \"http://\")}{h}/api\"; // c\n", "var u = $\"{(s ? \"https://\" : \"http://\")}{h}/api\"; // c\n"},
		{"cs", "var u = $\"http://{h}/api\"; // c\n", "var u = $\"http://{h}/api\";\n"},
		{"py", "a = f\"{d[\"a #b\"]}\" # c\n", "a = f\"{d[\"a #b\"]}\" # c\n"},
		{"py", "a = f'{d[\"a #b\"]}' # c\n", "a = f'{d[\"a #b\"]}'\n"},
		{"py", "a = t\"{d[\"a #b\"]}\" # c\n", "a = t\"{d[\"a #b\"]}\" # c\n"},
		{"py", "a = f\"{'}' + \"#b\"}\" # c\n", "a = f\"{'}' + \"#b\"}\" # c\n"},
		{"py", "a = f\"{x:{w}} {{y}} #1\" # c\nb = rf'\\d{n}' # d\n", "a = f\"{x:{w}} {{y}} #1\"\nb = rf'\\d{n}'\n"},
		{"py", "a = f\"{x:'>10}\" + f\"{y:'>10} #1\" # c\n", "a = f\"{x:'>10}\" + f\"{y:'>10} #1\" # c\n"},
		{"py", "a = f\"\"\"\n{d[\"a\"]} # b\n\"\"\" # c\n", "a = f\"\"\"\n{d[\"a\"]} # b\n\"\"\"\n"},
		{"py", "x = 1# it's\ny = 'a # b' # c\n", "x = 1\ny = 'a # b'\n"},
		{"rb", "a = b.map { |x| x }# it's\nc = 'd # e' # f's\n", "a = b.map { |x| x }# it's\nc = 'd # e' # f's\n"},
		{"cs", "var u = $\"{Get(new { x = 1 }, \"https://x.dev\")}\"; // c\n", "var u = $\"{Get(new { x = 1 }, \"https://x.dev\")}\"; // c\n"},
		{"cs", "var u = $\"{{//}} {n:N2}\"; // c\n", "var u = $\"{{//}} {n:N2}\";\n"},
		{"ts", "<?xml version=\"1.0\"?>\n<TS><source>http://x.dev</source></TS>\n", "<?xml version=\"1.0\"?>\n<TS><source>http://x.dev</source></TS>\n"},
		{"js", "if (ok) /[/*]/.test(q); // c\n/* d */\n", "if (ok) /[/*]/.test(q); // c\n/* d */\n"},
		{"js", "const a = (b + c) / 2; // half / \"it\"\n", "const a = (b + c) / 2;\n"},
		{"js", "a(); // c\rb();\r", "a(); // c\rb();\r"},
		{"", "# Title\n\n\n\n// text /* x */\n", "# Title\n\n\n\n// text /* x */\n"},
	} {
		if got := FilterCode(c.in, c.lang, config.FilterMinimal); got != c.want {
			t.Errorf("%s:\n%q\nwant\n%q", c.lang, got, c.want)
		}
	}
}

func TestFilterCodeFoldsFunctions(t *testing.T) {
	const long = "\n\ta()\n\tb()\n\tc()\n\td()\n"
	for _, c := range []struct{ lang, in, want string }{
		{"go", "type T struct {\n\ta int\n\tb int\n\tc int\n\td int\n}\n\nfunc (t *T) F(x interface{}) (int, error) {" + long + "}\n\nfunc G() int { return 1 }\n",
			"type T struct {\n\ta int\n\tb int\n\tc int\n\td int\n}\n\nfunc (t *T) F(x interface{}) (int, error) { ... }\n\nfunc G() int { return 1 }\n"},
		{"go", "func F(x interface{}) error {" + long + "}\n", "func F(x interface{}) error { ... }\n"},
		{"ts", "export class A extends B {\n  x = 1;\n  async f({ a }: { a: string }): Promise<void> {" + long + "  }\n}\nexport const g = (a: number) => {" + long + "};\n",
			"export class A extends B {\n  x = 1;\n  async f({ a }: { a: string }): Promise<void> { ... }\n}\nexport const g = (a: number) => { ... };\n"},
		{"java", "public class A {\n  int f() throws X {\n    if (a) {\n      s = \"}\";\n    }\n    return 1;\n  }\n}\n", "public class A {\n  int f() throws X { ... }\n}\n"},
		{"tsx", "export function Button({\n  a,\n  b,\n  c,\n  ...rest\n}: Props) {" + long + "}\n", "export function Button({\n  a,\n  b,\n  c,\n  ...rest\n}: Props) { ... }\n"},
		{"js", "import a from 'a'\nconst b = c()\nif (b) {" + long + "}\nit('works', () => {" + long + "})\n", "import a from 'a'\nconst b = c()\nif (b) {" + long + "}\nit('works', () => { ... })\n"},
		{"go", "var commands = map[string]func([]string) error{" + long + "}\n\nfunc F(\n\ta int,\n) {" + long + "}\n", "var commands = map[string]func([]string) error{" + long + "}\n\nfunc F(\n\ta int,\n) { ... }\n"},
		{"java", "@Json\npublic record P(int x) {" + long + "}\n", "@Json\npublic record P(int x) {" + long + "}\n"},
		{"rs", "fn f<T>(x: T) -> u8\nwhere T: Copy {" + long + "}\n", "fn f<T>(x: T) -> u8\nwhere T: Copy { ... }\n"},
		{"py", "import a\n\nclass B:\n    x = 1\n\n    async def f(self,\n                y):\n        \"\"\"Doc\nnot indented\n        \"\"\"\n        z()\n        return y\n\n    def g(self):\n        return 1\n\nb = B()\n",
			"import a\n\nclass B:\n    x = 1\n\n    async def f(self,\n                y):\n        ...\n\n    def g(self):\n        return 1\n\nb = B()\n"},
		{"rb", "class A\n  def f\n    a\n    b\n    c\n  end\nend\n", "class A\n  def f\n    ...\n  end\nend\n"},
	} {
		if got := FilterCode(c.in, c.lang, config.FilterAggressive); got != c.want {
			t.Errorf("%s:\n%s\nwant\n%s", c.lang, got, c.want)
		}
	}
}

// The lines stay in order, up to the last one, and only a time or an ID makes no difference.
func TestDeduplicateLinesKeepsTheOrder(t *testing.T) {
	in := "2026-12-25 10:00:00 start\n10:00:01 poll 5f3a9c1b2d\n10:00:02 user 12345678 joined\n10:00:03 poll 6a4b8d2c3e\n10:00:04 user 87654321 joined\ndeadbeef\nfacefeed\npanic: x\n"
	want := "2026-12-25 10:00:00 start\n10:00:02 user 12345678 joined\n10:00:03 poll 6a4b8d2c3e (×2)\n10:00:04 user 87654321 joined\ndeadbeef\nfacefeed\npanic: x"
	if got := DeduplicateLines(in); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := DeduplicateLines(strings.Repeat("a\nb\n", 3)); got != "a (×3)\nb (×3)" {
		t.Errorf("got %q", got)
	}
}
