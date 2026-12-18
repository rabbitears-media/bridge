@./README.md

- `bridge/` and `web/` each own their ecosystem's tooling.
- This repository alone may name Radarr, Sonarr or any media manager; the
  server and client repos never do.
- Only write succinct comments where necessary to explain intent, invariants and
  side effects when those are non-obvious and cannot be easily inferred through
  analysis of the code.
- Architecture is service-oriented: domain models, repositories, the server
  client, the media manager adapters, the reconciler and HTTP handlers live in
  separate packages under `bridge/internal/`.
- Schema rules (those of the server that apply here):
  - PKs are UUIDv7; `uid.ID` in Go, 16-byte BLOBs in SQLite, lowercase strings
    in the API. `registration` is the one-row exception.
  - Tables carry `created_at` and `modified_at` (Unix ms set in Go).
  - Tables carry `created_by` and `modified_by` where a user acted; they hold
    the server's account id as text, since the bridge has no accounts table.
  - Store temporal values as UTC instants.
  - Model relationally; no JSON columns.
- Versions are `1.0.N`, `N` being the commit count of the tagged commit;
  `scripts/cut-release.sh` holds `MAJOR_MINOR`. `api/openapi.yaml` has its own
  SemVer in `info.version`: major for breaks, minor for adds, patch for fixes.
- `bridge/internal/rabbitears/openapi.yaml` pins the server API the client is written
  against; `make spec VERSION=<server version>` refreshes it.
