-- Python packages join the libraries. SQLite cannot change a CHECK in place,
-- so the table is copied. The list of formats now lives in the code alone:
-- the next one needs no migration.

CREATE TABLE package_files_new (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    format     TEXT NOT NULL,            -- maven, npm, pypi, cargo
    name       TEXT NOT NULL,
    repo       TEXT NOT NULL,
    version    TEXT NOT NULL,
    filename   TEXT NOT NULL,
    media_type TEXT NOT NULL,
    digest     TEXT NOT NULL,
    size       INTEGER NOT NULL,
    sha1       TEXT NOT NULL,
    md5        TEXT NOT NULL,
    sha512     TEXT NOT NULL,
    metadata   TEXT NOT NULL DEFAULT '', -- what the ecosystem's index says about the version
    created_by TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE (repo, version, filename)
);
INSERT INTO package_files_new (id, format, name, repo, version, filename, media_type, digest, size, sha1, md5, sha512, metadata, created_by, created_at)
    SELECT id, format, name, repo, version, filename, media_type, digest, size, sha1, md5, sha512, metadata, created_by, created_at FROM package_files;
DROP TABLE package_files;
ALTER TABLE package_files_new RENAME TO package_files;
