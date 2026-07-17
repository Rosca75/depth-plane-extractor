// main.go — the entry point of the application.
//
// In Go, every executable program starts in a package called "main" with a
// function called main(). This file does exactly one job: configure and start
// the Wails runtime, which opens a native window whose content is our
// embedded HTML/CSS/JS frontend (the static/ directory).
package main

import (
	// "embed" lets us compile the static/ directory INTO the executable, so
	// the shipped .exe is self-contained (no loose HTML files next to it).
	// The blank import (underscore) is required to activate //go:embed.
	"embed"
	"io/fs"
	"log"

	// Wails v2 — the framework that bridges Go and the WebView2 frontend.
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

// The //go:embed directive below tells the Go compiler to bundle every file
// under static/ (recursively, including files starting with "." or "_",
// which is what the "all:" prefix means) into the `assets` variable.
//
//go:embed all:static
var assets embed.FS

func main() {
	// The embedded filesystem contains paths like "static/index.html".
	// The frontend, however, expects to be served from the root ("/"), so we
	// use fs.Sub to strip the leading "static/" prefix. This is why asset
	// paths in index.html must NOT start with "/static/" (see CLAUDE.md §5).
	staticFS, err := fs.Sub(assets, "static")
	if err != nil {
		// This can only fail if the "static" directory is missing from the
		// embed, which would be a build-time mistake — fail loudly.
		log.Fatalf("failed to locate embedded static/ directory: %v", err)
	}

	// Create our application struct. All of its exported (capitalised)
	// methods become callable from JavaScript as window.go.main.App.Method().
	app := NewApp()

	// wails.Run boots the native window and blocks until the window closes.
	err = wails.Run(&options.App{
		Title:     "Smart Depth-Plane Extractor",
		Width:     1360,
		Height:    920,
		MinWidth:  1024,
		MinHeight: 700,
		AssetServer: &assetserver.Options{
			// Serve the embedded frontend files to the WebView.
			Assets: staticFS,
		},
		// Enable native file drag-and-drop: dropping a file onto the window
		// gives the frontend its REAL filesystem path (a plain browser drop
		// would only give file contents, never the path the backend needs).
		DragAndDrop: &options.DragAndDrop{
			EnableFileDrop: true,
		},
		// OnStartup runs once the runtime is ready; we store the context so
		// bound methods can call Wails runtime APIs (dialogs, events, …).
		OnStartup: app.startup,
		// Bind exposes the App struct's exported methods to JavaScript.
		Bind: []interface{}{
			app,
		},
	})
	if err != nil {
		log.Fatalf("error running Wails application: %v", err)
	}
}
