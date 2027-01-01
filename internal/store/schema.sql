CREATE TABLE issues (
  seq        INTEGER PRIMARY KEY,
  project    TEXT    NOT NULL,
  number     INTEGER NOT NULL, -- counts from 1 in each project
  text       TEXT    NOT NULL, -- the first line is the title
  state      TEXT    NOT NULL CHECK (state IN ('todo', 'doing', 'waiting', 'done')),
  owner      TEXT,             -- who took it, or finished it
  author     TEXT    NOT NULL, -- who filed it
  created_at INTEGER NOT NULL, -- unix milliseconds, like all times here
  moved_at   INTEGER NOT NULL, -- when it came to this state
  UNIQUE (project, number),
  CHECK ((state = 'todo') = (owner IS NULL))
) STRICT;

CREATE TABLE notes (
  seq        INTEGER PRIMARY KEY,
  issue      INTEGER NOT NULL REFERENCES issues (seq),
  question   INTEGER NOT NULL CHECK (question IN (0, 1)),
  text       TEXT    NOT NULL,
  author     TEXT    NOT NULL,
  created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX notes_issue ON notes (issue);

-- What an issue was before each change, to undo it.
CREATE TABLE changes (
  seq        INTEGER PRIMARY KEY,
  issue      INTEGER NOT NULL REFERENCES issues (seq),
  text       TEXT,             -- null if the change left it as it was
  state      TEXT    NOT NULL,
  owner      TEXT,
  moved_at   INTEGER NOT NULL,
  author     TEXT    NOT NULL, -- who made the change
  created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX changes_issue ON changes (issue);
