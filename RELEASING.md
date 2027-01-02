# Releasing

The version is a git tag, and nothing else has to change: Go puts the tag in
the command, and `i5 --version` prints it.

Until 1.0.0, raise the first of these that fits what is in `main` since the last
version:

- the **minor** (0.1.2 to 0.2.0) when something is added, when something that
  people or agents already use stops working as it did, or when `issues.db`
  changes: it is updated by itself, but an older `i5` cannot open it again
- the **patch** (0.1.2 to 0.1.3) for everything else

## Steps

1. Tag what is in `main`, once its CI has passed:

   ```sh
   git fetch origin
   git tag v0.1.0 origin/main
   git push origin v0.1.0
   ```

2. [CI](.github/workflows/ci.yml) runs the tests on Linux and macOS, builds the
   archives for both, signs where they came from, and leaves a draft in
   [Releases](https://github.com/gustavofsantos/issues/releases). Its notes are
   the titles of the pull requests: say at the top what changes for who uses i5,
   and whether `issues.db` changes. Then publish it.

3. Update the Homebrew formula. This checks the signature, installs the new
   version on macOS and Linux, and only then changes the formula:

   ```sh
   gh workflow run i5.yml -R gustavofsantos/homebrew-tap
   ```

A tag never moves, and a published release never changes. If something is wrong,
fix it in `main` and release the next number.

To see the archives of the current commit: `make dist`.
