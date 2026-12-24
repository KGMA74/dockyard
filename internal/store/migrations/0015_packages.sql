-- Index of the libraries (Maven, npm) stored as OCI manifests under pkg/…
-- The manifests are the source of truth: both tables can be rebuilt from
-- them (POST /api/admin/packages/reindex). The index is what makes checksums,
-- listings and npm documents cheap to serve.

CREATE TABLE package_files (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    format     TEXT NOT NULL CHECK (format IN ('maven', 'npm', 'cargo')),
    name       TEXT NOT NULL,            -- bf.kgmadev:thil-starter, @kgmadev/auth
    repo       TEXT NOT NULL,            -- pkg/maven/bf/kgmadev/thil-starter
    version    TEXT NOT NULL,
    filename   TEXT NOT NULL,
    media_type TEXT NOT NULL,
    digest     TEXT NOT NULL,            -- sha256:…, the blob
    size       INTEGER NOT NULL,
    sha1       TEXT NOT NULL,
    md5        TEXT NOT NULL,
    sha512     TEXT NOT NULL,
    metadata   TEXT NOT NULL DEFAULT '', -- npm: the version's package.json
    created_by TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE (repo, version, filename)
);

-- npm dist-tags (latest, beta…). In storage: tags on the version's manifest.
CREATE TABLE package_tags (
    repo    TEXT NOT NULL,
    tag     TEXT NOT NULL,
    version TEXT NOT NULL,
    PRIMARY KEY (repo, tag)
);
