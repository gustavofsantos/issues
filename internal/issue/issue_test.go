package issue

import (
	"strings"
	"testing"
)

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"Fix it\n":                          "Fix it",
		"\n\n  indented\n\n":                "  indented",
		"one  \r\ntwo\rthree":               "one\ntwo\nthree",
		"\x1b[1;31mFAIL\x1b[0m\ta_test":     "FAIL\ta_test",
		"\x1b]8;;https://x\x07link\x07":     "link",
		"bell\a and \u009b31m":              "bell and 31m",
		"half \xc3":                         "half \uFFFD",
		"caf\u00e9 \u65e5\u672c \U0001f600": "caf\u00e9 \u65e5\u672c \U0001f600",
	} {
		got := Clean(in)
		if got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
		if again := Clean(got); again != got {
			t.Errorf("Clean(%q) = %q", got, again)
		}
	}
}

func TestSplit(t *testing.T) {
	for text, want := range map[string][2]string{
		"Title":             {"Title", ""},
		"A\ttitle \n\nBody": {"A title", "Body"},
		"Title\nBody\n\nx":  {"Title", "Body\n\nx"},
	} {
		if title, body := Split(text); title != want[0] || body != want[1] {
			t.Errorf("Split(%q) = %q, %q", text, title, body)
		}
	}
}

func TestCheckIssue(t *testing.T) {
	for text, want := range map[string]string{
		"Title": "",
		strings.Repeat("\u00e9", MaxTitle) + "\nbody":   "",
		strings.Repeat("\u00e9", MaxTitle+1) + "\nbody": "Write a short title",
		"":                                       "the text is missing",
		"\u200b":                                 "the text is missing",
		"\u200b\nbody":                           "nothing to read",
		"Title\n" + strings.Repeat("x", MaxText): "tail -20",
	} {
		err := CheckIssue(text)
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("CheckIssue(%.20q) = %v, want %q", text, err, want)
		}
	}
}
