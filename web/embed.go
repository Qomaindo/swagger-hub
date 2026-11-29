// Package web holds the HTML templates and static assets, embedded into the binary.
//
// static/css/app.css is built by `make css` and is not committed; build it before `go build`
// or the embedded copy will be missing styles.
package web

import (
	"embed"
	"io/fs"
	"os"
)

//go:embed templates static
var embedded embed.FS

// Templates returns the page templates. With fromDisk set (development) they are read from
// web/templates on every request, so edits show without a rebuild.
func Templates(fromDisk bool) fs.FS {
	if fromDisk {
		if _, err := os.Stat("web/templates"); err == nil {
			return os.DirFS("web/templates")
		}
	}
	sub, _ := fs.Sub(embedded, "templates")
	return sub
}

// Static returns the files served under /static, from disk in development.
func Static(fromDisk bool) fs.FS {
	if fromDisk {
		if _, err := os.Stat("web/static"); err == nil {
			return os.DirFS("web/static")
		}
	}
	sub, _ := fs.Sub(embedded, "static")
	return sub
}
