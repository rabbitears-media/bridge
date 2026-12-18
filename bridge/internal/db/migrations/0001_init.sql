CREATE TABLE registration (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  extension_id TEXT NOT NULL,
  server_url TEXT NOT NULL,
  api_key TEXT NOT NULL,
  webhook_secret TEXT NOT NULL,
  proxy_secret TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE TABLE manager (
  id BLOB NOT NULL PRIMARY KEY,              -- UUIDv7
  kind TEXT NOT NULL UNIQUE CHECK (kind IN ('radarr','sonarr')),
  url TEXT NOT NULL,
  api_key TEXT NOT NULL,
  quality_profile_id INTEGER NOT NULL,
  root_folder TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  modified_at INTEGER NOT NULL,
  created_by TEXT,                          -- server account id; no local table to reference
  modified_by TEXT
);
