package main

import (
	"embed"
	"io/fs"
	"net/http"
)

// web/dist holds the IronRDP browser client (built by scripts/build-webclient.ps1).
//
//go:embed all:web/dist
var webFS embed.FS

//go:embed all:web/manage
var manageFS embed.FS

func manageHandler() http.Handler {
	sub, err := fs.Sub(manageFS, "web/manage")
	if err != nil {
		panic(err)
	}
	return http.FileServer(http.FS(sub))
}

func uiFS() fs.FS {
	sub, err := fs.Sub(webFS, "web/dist")
	if err != nil {
		return webFS
	}
	return sub
}

func uiHandler() http.Handler { return http.FileServer(http.FS(uiFS())) }

func uiInstalled() bool {
	for _, path := range []string{
		"index.html",
		"session.html",
		"web-rdp.js",
		"iron-remote-desktop/iron-remote-desktop.js",
		"iron-remote-desktop-rdp/iron-remote-desktop-rdp.js",
	} {
		info, err := fs.Stat(uiFS(), path)
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	return true
}
