-- Tags that never move once pushed. A tag is immutable when any rule matches
-- both its repository and its name.
CREATE TABLE tag_rules (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    repo_pattern TEXT NOT NULL,
    tag_pattern  TEXT NOT NULL,
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE (repo_pattern, tag_pattern)
);
