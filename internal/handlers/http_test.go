package handlers

import (
	"strings"
	"testing"
)

func TestWgetToStdout(t *testing.T) {
	cases := map[string]bool{
		"-qO- https://x.dev":                  true,
		"-qO - https://x.dev":                 true,
		"-O - https://x.dev":                  true,
		"-O- https://x.dev":                   true,
		"-nvO- https://x.dev":                 true,
		"--output-document=- https://x.dev":   true,
		"--output-document - https://x.dev":   true,
		"-O out.html https://x.dev":           false,
		"-qO out.html https://x.dev":          false,
		"--output-document=out https://x.dev": false,
		"-t3O- https://x.dev":                 false, // tries = "3O-"
		"https://x.dev":                       false,
		"-q -- -O-":                           false,
	}
	for in, want := range cases {
		if got := wgetToStdout(strings.Fields(in)); got != want {
			t.Errorf("wgetToStdout(%q) = %v, want %v", in, got, want)
		}
	}
}
