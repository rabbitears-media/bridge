// Package webui embeds the admin web module, the build of web/, which the
// bridge serves under /ui/.
package webui

import (
	"embed"
	"io/fs"
)

// site holds web/dist as `make build` copied it; a plain `go build` embeds
// whatever is there, which in a fresh checkout is nothing.
//
//go:embed all:site
var site embed.FS

// Site is the embedded web build.
func Site() fs.FS {
	sub, err := fs.Sub(site, "site")
	if err != nil {
		panic(err)
	}
	return sub
}
