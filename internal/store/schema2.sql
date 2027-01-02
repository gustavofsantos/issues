-- What version 2 adds to schema.sql: a person deletes issues, and undoes changes.

ALTER TABLE issues ADD COLUMN deleted INTEGER NOT NULL DEFAULT 0 CHECK (deleted IN (0, 1));

ALTER TABLE changes ADD COLUMN deleted INTEGER NOT NULL DEFAULT 0 CHECK (deleted IN (0, 1));
ALTER TABLE changes ADD COLUMN note INTEGER REFERENCES notes (seq); -- what the change wrote
ALTER TABLE changes ADD COLUMN undone INTEGER NOT NULL DEFAULT 0 CHECK (undone IN (0, 1));
