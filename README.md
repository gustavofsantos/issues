# i5

A small issue tracker for the terminal, shared by you and your coding agents.
It keeps what is left to do in each repository, and everything stays on your
computer.

Agents see what is open, take an issue, ask you when they need a decision, and
file what they find on the way. You read and answer in the same list.

> **Status:** early. The commands, the keys and the output can still change.

## Install

On macOS or Linux, with [Homebrew](https://brew.sh):

```sh
brew install gustavofsantos/tap/i5
```

Without it, download an archive from the
[releases](https://github.com/gustavofsantos/issues/releases), or build it with
Go 1.27 or newer: `go install github.com/gustavofsantos/issues/cmd/i5@latest`.
`gh attestation verify <archive> -R gustavofsantos/issues` proves that an archive
was built from this repository. i5 needs git.

## Use

Run `i5` in a repository to see its issues. The list changes as your agents work:

```
    Project:     mem1
    Issues:      4 open

    Waiting for you 1
    Export: ISO dates or local dates?                             codex   14

    Doing 1
    Fix the Safari export button                            claude-code   12

    To do 2
    Add CSV export                                                         9
    Document the export format                                            16

    enter open   a add   n answer   m move   e edit   d delete      esc quit
```

| Key     | What it does                                                        |
| ------- | ------------------------------------------------------------------- |
| `enter` | opens the issue in its place, with its notes                        |
| `a`     | adds an issue                                                       |
| `n`     | answers a question, or leaves a note                                |
| `m`     | picks the issue up: `↑` `↓` carry it, `enter` leaves it, `esc` puts it back |
| `e`     | opens the text in your `$EDITOR`                                    |
| `d`     | deletes the issue                                                   |

Nothing asks if you are sure, because `ctrl+z` undoes each of these until you
close i5. An issue that an agent abandoned is free again when you carry it to
To do.

Agents and scripts use commands:

```
$ i5 list
14	waiting	codex	Export: ISO dates or local dates?
12	doing	claude-code	Fix the Safari export button
9	todo	-	Add CSV export

$ i5 take 9
9 is yours

$ echo "Columns: same as the list, or all?" | i5 ask 9
9 is waiting for an answer
```

These are all the commands:

```
i5 list [state]         what is open, or only todo, doing, waiting or done
i5 show <id>            an issue and its notes
i5 add                  file an issue, read from stdin; prints its number
i5 take <id>            say that you are on it; fails if someone has it
i5 note <id>            add a note, read from stdin
i5 ask <id>             add a question, read from stdin, and wait for a person
i5 done <id>            finish it
i5 guide                the manual for agents, in one page
```

An issue is a text, whose first line is the title, and the notes added to it.
What waits for your answer comes first in the list. After that, what is being
done, and then what is to do, each from the oldest to the newest. Your note on an
issue that is waiting is the answer, and gives it back to who asked.

The project is the git repository you are in, named after its directory; its
worktrees are the same project, and so are two repositories with the same name.
Outside of a repository, i5 lists every project, and `mem1/14` is the issue 14 of
`mem1`.

Nothing else is built in, because other programs do it:

```sh
i5 list | grep -i export                          # search
i5 list todo | fzf | cut -f1 | xargs i5 take      # pick one
i5 show 12 | claude -p "Fix this"                 # hand it to an agent
(echo "make check fails"; make check 2>&1 | tail -20) | i5 add
```

## Agents

In Claude Code, put this in `~/.claude/settings.json`, so that every session
starts with the manual and the state of the project:

```json
{
  "hooks": {
    "SessionStart": [
      { "hooks": [{ "type": "command", "command": "i5 guide" }] }
    ]
  },
  "permissions": { "allow": ["Bash(i5 *)"] }
}
```

For other agents, add this line to the `AGENTS.md` of each project:

```
Run `i5 guide` before you start a task, and follow it.
```

i5 recognizes Claude Code, Cursor, Codex and Gemini CLI from the variables they
set, and signs what they write. An agent cannot finish what another one took, and
only you delete an issue, in the interface.

## Privacy

i5 makes no network connections. The command talks to a background process
through a unix socket that only your user can open. That process starts by
itself and stops after 30 minutes without use.

Data is in `~/.local/share/issues`, or in `$ISSUES_DIR`: `issues.db` has the
issues, including those that you deleted, `drafts` has what you wrote in your
editor and was not saved yet, and `daemon.log` has starts, stops and errors,
never the text of an issue. The files are not encrypted. Agents that read an
issue send it to their own provider, like any other file they read.

## License

[Apache 2.0](LICENSE). To take part, see [CONTRIBUTING.md](CONTRIBUTING.md).
