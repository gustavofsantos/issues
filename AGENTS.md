# Working on i5

- i5 does one thing: it keeps the list of what is left to do. What another
  program does, such as searching, scheduling or notifying, stays out. So do
  priorities, due dates, tags and dependencies.
- No network, ever: no listener but the unix socket, no client to any host.
- Only the daemon opens the database. Everything else uses `internal/client`.
- The rules about who can do what are in `internal/store`, so that they are the
  same for everyone.
- Never write the text of an issue or a note to the log.
- Output is for pipes: plain text, one issue per line, columns separated by tabs.
- Errors say what to do next; agents learn the tool from them.
- Code, commands and interface text are in plain English.

`make` lists the commands for working on i5. Check with `make check`, which
checks what CI does.

## Tests

Few, and each for a reason. There are three kinds:

- **Features**, in `features/`: what i5 promises to the people and agents who
  use it, in their words. They run the real command and daemon. Write the
  scenario before the code. A detail is not a scenario.
- **Unit tests**, next to the code: one package at a time, for what a feature
  would show badly, such as a function with many cases.
- **Random sessions**, in `cmd/i5/fuzz_test.go`: what must be true after any
  command, whatever came before. They do not repeat what a feature says. Run
  `make fuzz` after a change to the rules or to what is saved, and commit the
  failing input that it leaves in `testdata` along with the fix.

Before you add a test, look for the one that should have caught the problem.
