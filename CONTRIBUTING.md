# Contributing

i5 is made in public by one person, with coding agents.

- **Found a bug?** Open an issue with what you ran, what happened and what you
  expected.
- **Want to change something?** Open an issue before you write code, so that
  you do not work on something that will not be merged. i5 stays small on
  purpose. A typo needs no issue.
- **Found a vulnerability?** Follow [SECURITY.md](SECURITY.md) instead.

Never paste your own issues or your `issues.db`. To reproduce a problem on
throwaway data, use `make try`.

## Pull requests

- Read [AGENTS.md](AGENTS.md): its rules are for people too.
- Run `make check`, which checks what CI does.
- Prefer Go's standard library. A new dependency needs a reason in the pull
  request.
