-- What version 3 changes in schema2.sql: an issue is its latest revision, and
-- what it was before stays. Nothing that was saved changes or is lost, whatever
-- defect the program has.

ALTER TABLE issues RENAME TO old_issues;
ALTER TABLE notes RENAME TO old_notes;

CREATE TABLE issues (
  seq      INTEGER PRIMARY KEY,
  project  TEXT    NOT NULL,
  number   INTEGER NOT NULL, -- counts from 1 in each project
  revision INTEGER NOT NULL, -- the latest one
  UNIQUE (project, number),
  FOREIGN KEY (seq, revision) REFERENCES issue_revisions (issue, revision) DEFERRABLE INITIALLY DEFERRED
) STRICT;

CREATE TABLE issue_revisions (
  issue      INTEGER NOT NULL REFERENCES issues (seq),
  revision   INTEGER NOT NULL, -- starts at 1, which is the issue as it was filed
  text       TEXT    NOT NULL, -- the first line is the title
  state      TEXT    NOT NULL CHECK (state IN ('todo', 'doing', 'waiting', 'done')),
  owner      TEXT,             -- who took it, or finished it
  moved_at   INTEGER NOT NULL, -- when it came to this state
  deleted    INTEGER NOT NULL CHECK (deleted IN (0, 1)),
  -- Only what undoes has this: the revision that it brings back, or 0 if it
  -- undoes the filing. What came after that revision is undone.
  restores   INTEGER CHECK (restores >= 0 AND restores < revision),
  author     TEXT    NOT NULL, -- who made the revision
  created_at INTEGER NOT NULL,
  PRIMARY KEY (issue, revision),
  CHECK ((state = 'todo') = (owner IS NULL))
) STRICT, WITHOUT ROWID;

CREATE TABLE notes (
  seq        INTEGER PRIMARY KEY,
  issue      INTEGER NOT NULL REFERENCES issues (seq),
  revision   INTEGER, -- the one that it came with, and is undone with, if any
  question   INTEGER NOT NULL CHECK (question IN (0, 1)),
  text       TEXT    NOT NULL,
  author     TEXT    NOT NULL,
  created_at INTEGER NOT NULL,
  FOREIGN KEY (issue, revision) REFERENCES issue_revisions (issue, revision)
) STRICT;

-- The old changes have what an issue was before each of them, so a revision is
-- what the next change found, or else what the issue is now. The ones that were
-- undone are left out: what they did was not saved.
CREATE TEMP TABLE steps AS
  SELECT issue, change, author, created_at,
         row_number() OVER (PARTITION BY issue ORDER BY change) AS revision,
         lead(change) OVER (PARTITION BY issue ORDER BY change) AS next
  FROM (
    SELECT seq AS issue, 0 AS change, author, created_at FROM old_issues
    UNION ALL
    SELECT issue, seq, author, created_at FROM changes
    WHERE NOT undone AND NOT deleted -- before it was filed, an issue was "deleted"
  );

INSERT INTO issues (seq, project, number, revision)
  SELECT seq, project, number, (SELECT max(revision) FROM steps WHERE issue = old_issues.seq) FROM old_issues;

INSERT INTO issue_revisions (issue, revision, text, state, owner, moved_at, deleted, author, created_at)
  SELECT s.issue, s.revision,
         coalesce((SELECT c.text FROM changes c
                   WHERE c.issue = s.issue AND c.seq >= s.next AND c.text IS NOT NULL AND NOT c.undone
                   ORDER BY c.seq LIMIT 1), i.text),
         iif(s.next IS NULL, i.state, c.state),
         iif(s.next IS NULL, i.owner, c.owner),
         iif(s.next IS NULL, i.moved_at, c.moved_at),
         iif(s.next IS NULL, i.deleted, 0),
         s.author, s.created_at
  FROM steps s JOIN old_issues i ON i.seq = s.issue LEFT JOIN changes c ON c.seq = s.next
  ORDER BY s.issue, s.revision;

INSERT INTO notes (seq, issue, revision, question, text, author, created_at)
  SELECT n.seq, n.issue, s.revision, n.question, n.text, n.author, n.created_at
  FROM old_notes n LEFT JOIN changes c ON c.note = n.seq LEFT JOIN steps s ON s.change = c.seq;

DROP TABLE steps;
DROP TABLE changes;
DROP TABLE old_notes;
DROP TABLE old_issues;

CREATE INDEX notes_issue ON notes (issue);

CREATE TRIGGER issue_revisions_immutable BEFORE UPDATE ON issue_revisions BEGIN
  SELECT raise(ABORT, 'revisions never change');
END;
CREATE TRIGGER issue_revisions_kept BEFORE DELETE ON issue_revisions BEGIN
  SELECT raise(ABORT, 'revisions are never deleted');
END;
-- Also refuses INSERT OR REPLACE, which would change one.
CREATE TRIGGER issue_revisions_in_order BEFORE INSERT ON issue_revisions
WHEN new.revision <> 1 + (SELECT coalesce(max(revision), 0) FROM issue_revisions WHERE issue = new.issue) BEGIN
  SELECT raise(ABORT, 'a revision follows the latest one');
END;
CREATE TRIGGER notes_immutable BEFORE UPDATE ON notes BEGIN
  SELECT raise(ABORT, 'notes never change');
END;
CREATE TRIGGER notes_kept BEFORE DELETE ON notes BEGIN
  SELECT raise(ABORT, 'notes are never deleted');
END;

CREATE VIEW latest_issues AS
  SELECT i.seq, i.project, i.number, i.revision, r.text, r.state, r.owner, r.moved_at, r.deleted, r.restores,
         filed.author, filed.created_at
  FROM issues i
  JOIN issue_revisions r ON r.issue = i.seq AND r.revision = i.revision
  JOIN issue_revisions filed ON filed.issue = i.seq AND filed.revision = 1;

-- The notes that were not undone.
CREATE VIEW current_notes AS
  SELECT * FROM notes n
  WHERE n.revision IS NULL OR NOT EXISTS (
    SELECT 1 FROM issue_revisions r
    WHERE r.issue = n.issue AND r.revision > n.revision AND r.restores < n.revision);
