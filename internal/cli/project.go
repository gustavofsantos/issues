package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/gustavofsantos/issues/internal/issue"
)

// currentProject returns the project that dir is in, or nothing if it is not
// in a git repository.
func currentProject(dir string) (string, error) {
	// All the worktrees of a repository have the same common directory.
	cmd := exec.Command("git", "rev-parse", "--path-format=absolute", "--git-common-dir")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	var failure *exec.ExitError
	switch {
	case errors.As(err, &failure) && strings.Contains(string(failure.Stderr), "not a git repository"):
		return "", nil
	case errors.As(err, &failure):
		return "", fmt.Errorf("git does not say which repository this is: %s", strings.TrimSpace(string(failure.Stderr)))
	case err != nil:
		return "", fmt.Errorf("i5 needs git to know the project: %w", err)
	}
	return projectName(strings.TrimRight(string(out), "\n")), nil
}

// projectName names a project after the directory of its repository. The name
// is one word, because an id is.
func projectName(gitDir string) string {
	name := filepath.Base(gitDir)
	if strings.HasPrefix(name, ".") { // .git, or a bare one that is hidden among worktrees
		name = filepath.Base(filepath.Dir(gitDir))
	}
	name = strings.TrimSuffix(strings.ToValidUTF8(name, "-"), ".git")
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || !unicode.IsPrint(r) {
			return '-'
		}
		return r
	}, name)
}

// parseID reads 12, which is in the project here, or mem1/12. Agents copy ids
// along with the marks around them.
func parseID(text, here string) (project string, number int, err error) {
	id := strings.Trim(text, " \t\n#()[]`'\",.:")
	project = here
	if i := strings.LastIndexByte(id, '/'); i >= 0 {
		project, id = id[:i], id[i+1:]
	}
	number, err = strconv.Atoi(id)
	if err != nil || number < 1 {
		return "", 0, issue.Errorf("%.40q is not an issue, which is a number, such as 12. See what is open: i5 list", text)
	}
	if project == "" {
		return "", 0, issue.Errorf("%d of which project? This directory is not in a git repository. Say mem1/%[1]d, for example, or see all: i5 list", number)
	}
	return project, number, nil
}
