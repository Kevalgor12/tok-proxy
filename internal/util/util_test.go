package util

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestFormatNumber(t *testing.T) {
	for in, want := range map[int]string{0: "0", 42: "42", 1000: "1,000", 1234567: "1,234,567", -1500: "-1,500"} {
		if got := FormatNumber(in); got != want {
			t.Errorf("FormatNumber(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestDollar(t *testing.T) {
	for in, want := range map[float64]string{0: "$0.00", 0.001: "$0.0010", 2.5: "$2.50", -0.004: "-$0.0040", -3: "-$3.00"} {
		if got := Dollar(in); got != want {
			t.Errorf("Dollar(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestFormatBytes(t *testing.T) {
	for in, want := range map[int]string{512: "512 B", 2048: "2.0 KB", 5242880: "5.0 MB"} {
		if got := FormatBytes(in); got != want {
			t.Errorf("FormatBytes(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestTruncate(t *testing.T) {
	if got := Truncate("a\nb\nc\nd", 2); got != "a\nb\n[+2 more lines]" {
		t.Errorf("Truncate over limit = %q", got)
	}
	if got := Truncate("a\nb\nc\n", 2); got != "a\nb\n[+1 more lines]" {
		t.Errorf("the final line break counts as a line: %q", got)
	}
	if got := Truncate("a\nb", 5); got != "a\nb" {
		t.Errorf("Truncate under limit = %q", got)
	}
}

func setZone(t *testing.T, name string, offset int) {
	old := time.Local
	time.Local = time.FixedZone(name, offset)
	t.Cleanup(func() { time.Local = old })
}

func TestWithinDays(t *testing.T) {
	for _, offset := range []int{0, -8 * 3600, 5*3600 + 1800, 13 * 3600} {
		setZone(t, "test", offset)
		midnight := FirstDay(1)
		for name, tc := range map[string]struct {
			at     time.Time
			days   int
			inside bool
		}{
			"now":                    {time.Now(), 1, true},
			"midnight":               {midnight, 1, true},
			"before midnight":        {midnight.Add(-time.Second), 1, false},
			"yesterday":              {midnight.Add(-time.Second), 2, true},
			"six days ago":           {midnight.AddDate(0, 0, -6), 7, true},
			"before six days ago":    {midnight.AddDate(0, 0, -6).Add(-time.Second), 7, false},
			"long ago, a day's view": {time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), 1, false},
		} {
			if got := WithinDays(IsoAt(tc.at), tc.days); got != tc.inside {
				t.Errorf("offset %d, %s: WithinDays(%s, %d) = %v", offset, name, IsoAt(tc.at), tc.days, got)
			}
		}
	}
	if WithinDays("not-a-date", 7) {
		t.Error("unparseable timestamp should be false")
	}
}

func TestLocalTime(t *testing.T) {
	setZone(t, "IST", 5*3600+1800)
	const ts = "2026-12-31T19:00:00.000Z" // already the new year in India
	for name, got := range map[string][2]string{
		"day":   {LocalDay(ts), "2027-01-01"},
		"month": {LocalMonth(ts), "2027-01"},
		"week":  {LocalWeek(ts), "2026-W53"},
		"time":  {LocalTime(ts), "2027-01-01 00:30:00"},
		"bad":   {LocalDay("soon"), "soon"},
	} {
		if got[0] != got[1] {
			t.Errorf("%s = %q, want %q", name, got[0], got[1])
		}
	}
	if day, ok := ParseDay("2026-12-31"); !ok || IsoAt(day) != "2026-12-30T18:30:00.000Z" {
		t.Errorf("ParseDay = %v, %v", day, ok)
	}
	for _, bad := range []string{"", "2026-13-01", "31.12.2026", "2026-12-31T00:00:00Z"} {
		if _, ok := ParseDay(bad); ok {
			t.Errorf("ParseDay(%q) accepted it", bad)
		}
	}
}

func TestRelativeTime(t *testing.T) {
	for want, ago := range map[string]time.Duration{
		"0s ago": 0, "5m ago": 5 * time.Minute, "3h ago": 3 * time.Hour, "2d ago": 49 * time.Hour,
		"2mo ago": 61 * 24 * time.Hour, "1y ago": 362 * 24 * time.Hour, "2y ago": 750 * 24 * time.Hour,
	} {
		if got := RelativeTime(IsoAt(time.Now().Add(-ago))); got != want {
			t.Errorf("%v ago = %q, want %q", ago, got, want)
		}
	}
}

func TestStripAnsi(t *testing.T) {
	for in, want := range map[string]string{
		"\x1b[31mred\x1b[0m":                      "red",
		"\x1b[?25l\x1b[2Khidden cursor\x1b[1G":    "hidden cursor",
		"\x1b[38;5;12mblue\x1b[m":                 "blue",
		"\x1b]8;;https://a.b\x07link\x1b]8;;\x07": "link",
		"\x1b]0;title\x1b\\text":                  "text",
		"windows\r\nline ends\r\n":                "windows\nline ends\n",
		"10%\r50%\r100%\r\ndone\n":                "100%\ndone\n",
		"10%\r100%\n":                             "100%\n",
		"⠋ building\n  ⠹ still\n":                 "building\n  still\n",
		"a table of ⠋ dots":                       "a table of ⠋ dots",
		"array[0m]":                               "array[0m]",
	} {
		if got := StripAnsi(in); got != want {
			t.Errorf("StripAnsi(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDecodeJSON(t *testing.T) {
	type cache struct {
		TTL int `json:"ttl"`
	}
	type config struct {
		Name  string `json:"name"`
		Cache cache  `json:"cache"`
	}
	for in, want := range map[string]string{
		"":                                "",
		" \n":                             "",
		"\xef\xbb\xbf{\"name\":\"b\"}":    "",
		"{\"name\":\"b\"}":                "",
		"{\n\"name\": \"b\",\n}":          "line 3 is not valid JSON",
		"{\n// why\n\"name\": \"b\"}":     "line 2 is not valid JSON",
		"{\"name\": \"b\"} x":             "line 1 is not valid JSON",
		"{\n\"cache\": {\"ttl\": \"9\"}}": "line 2: \"cache.ttl\" has the wrong type (string)",
	} {
		c := config{Name: "a", Cache: cache{5}}
		err := DecodeJSON([]byte(in), &c)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("DecodeJSON(%q) = %v, want %q", in, err, want)
		}
		if c.Cache.TTL != 5 {
			t.Errorf("DecodeJSON(%q) changed another setting: %+v", in, c)
		}
	}
}

func TestReplaceFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sub", "settings.json")
	if err := ReplaceFile(file, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceFile(file, []byte("two")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(file); string(b) != "two" {
		t.Errorf("content = %q", b)
	}
	if left, _ := os.ReadDir(filepath.Dir(file)); len(left) != 1 {
		t.Errorf("files left behind: %v", left)
	}

	// A link stays a link, and the file it points to changes.
	link := filepath.Join(dir, "link.json")
	if os.Symlink(file, link) == nil {
		if err := ReplaceFile(link, []byte("three")); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(file); string(b) != "three" {
			t.Errorf("content behind the link = %q", b)
		}
		if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Errorf("the link is gone: %v", err)
		}
	}
	nowhere := filepath.Join(dir, "nowhere.json")
	if os.Symlink(filepath.Join(dir, "missing", "settings.json"), nowhere) == nil {
		if err := ReplaceFile(nowhere, []byte("three")); err == nil {
			t.Error("a link that leads nowhere was replaced")
		}
		if info, err := os.Lstat(nowhere); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Errorf("the link that leads nowhere is gone: %v", err)
		}
	}

	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(file); info.Mode().Perm() != 0o600 {
			t.Errorf("a new file has mode %v", info.Mode())
		}
		os.Chmod(file, 0o640)
		ReplaceFile(file, []byte("four"))
		if info, _ := os.Stat(file); info.Mode().Perm() != 0o640 {
			t.Errorf("the mode changed to %v", info.Mode())
		}
	}
	if os.Getuid() == 0 {
		return // root can write to every file
	}
	os.Chmod(file, 0o400)
	defer os.Chmod(file, 0o600)
	before, _ := os.ReadFile(file)
	if err := ReplaceFile(file, []byte("five")); err == nil {
		t.Error("a read-only file was replaced")
	}
	if b, _ := os.ReadFile(file); string(b) != string(before) {
		t.Errorf("a read-only file changed to %q", b)
	}
}

func TestStripColorsKeepsCarriageReturns(t *testing.T) {
	if got := StripColors("\x1b[31m-a\rb\x1b[0m\r\nc"); got != "-a\rb\nc" {
		t.Errorf("got %q", got)
	}
}
