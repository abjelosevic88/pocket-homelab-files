-- Short ids for files and folders, so another Pocket app can point to one:
-- pocket://files/file/<id>, opened at /file/<id>. One per person and place
-- (the place as that person knows it: "home", "share:7", "mount:2"); a
-- rename or move takes the id along, a delete keeps it (restoring from the
-- trash brings the file back to the same address).
CREATE TABLE item_ids (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  space      TEXT NOT NULL,
  path       TEXT NOT NULL,
  is_dir     INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
  UNIQUE (user_id, space, path)
);
