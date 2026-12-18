# Rabbit Ears Bridge
An extension for the Rabbit Ears media server that sends approved media
requests to Radarr (movies) and Sonarr (shows).

------------------------------------------------------------------------
## What
The bridge runs beside the Rabbit Ears server and talks to it over the
server's API.
- It registers with the server once, by pairing code.
- Every five minutes, and whenever the server sends a webhook, it reads the
  server's approved requests and sends each to Radarr or Sonarr, which add the
  title and search for it. The request becomes `processing`.
- A request a manager refuses becomes `failed`, with the manager's message as
  the reason.
- When the manager has imported the file (every wanted season, for a show),
  the bridge sets the request's `importedAt`.
- A Media managers page in the Rabbit Ears admin sets up each manager: URL,
  API key, quality profile and root folder.

------------------------------------------------------------------------
## Running
Run the `rabbit-ears-bridge` binary from a release archive, or `make -C bridge
run`. It is configured by environment:
- `RABBIT_EARS_BRIDGE_PORT`: the port to listen on; default `8478`.
- `RABBIT_EARS_BRIDGE_DB`: the SQLite database file; default `Rabbit Ears
  Bridge/bridge.db` under the user's config directory, which is made private.

While unregistered, the bridge logs a pairing code at start and shows it on its
status page at `/`. In the Rabbit Ears admin, add the bridge under Extensions
with its address and that code. A revoked registration is deleted and the
bridge makes a new code.

------------------------------------------------------------------------
## Building
- Go, and Node LTS for the admin module, which `make build` embeds in the
  binary.
- `make deps` installs the rest.
- `make test` runs every gate CI enforces.
- `make test-e2e SERVER=<server checkout>` runs the bridge against a server
  built from that checkout; `make test` and CI leave it out.
- `make release` tags a version once CI is green; the tag publishes the
  release.

------------------------------------------------------------------------
## Repository layout
- `bridge/` Go module: `cmd/rabbit-ears-bridge/` the binary, `api/` the admin
  API's OpenAPI spec, `internal/` the packages.
- `web/` the admin module, TypeScript and React, built to `dist/admin.js`.
- `scripts/` release tooling.
- `changelog-bridge.json` the release notes.


------------------------------------------------------------------------
*End of README*
