package cli

import "testing"

func TestProjectName(t *testing.T) {
	for dir, want := range map[string]string{
		"/code/mem1/.git":                    "mem1",
		"/code/mem1/.bare":                   "mem1",
		"/srv/mem1.git":                      "mem1",
		"/code/morgan/.git/modules/gpui-kit": "gpui-kit",
		"/code/My App\t2/.git":               "My-App-2",
	} {
		if got := projectName(dir); got != want {
			t.Errorf("projectName(%q) = %q, want %q", dir, got, want)
		}
	}
}

func TestParseID(t *testing.T) {
	for text, want := range map[string]struct {
		project string
		number  int
	}{
		"12":        {"here", 12},
		"#12":       {"here", 12},
		"`mem1/12`": {"mem1", 12},
		"0":         {},
		"-1":        {},
		"mem1/":     {},
		"/":         {},
		"twelve":    {},
	} {
		project, number, err := parseID(text, "here")
		if project != want.project || number != want.number || (err == nil) != (number > 0) {
			t.Errorf("parseID(%q) = %q, %d, %v", text, project, number, err)
		}
	}
}
