// Package app wires together the Wails application: metadata, services,
// windows, and the embedded frontend assets.
package app

import (
	"embed"

	"log"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/HanoCode/CachePal/internal/services"
)

// Run builds and starts the CachePal desktop application. The embedded
// frontend is passed in from package main, which owns the //go:embed
// directive so that frontend/dist resolves relative to the module root.
func Run(assets embed.FS) {
	// Register a custom event whose associated data type is string. The
	// binding generator picks up registered events and provides a strongly
	// typed JS/TS API for them.
	application.RegisterEvent[string]("time")

	// Create a new Wails application by providing the necessary options.
	// 'Name' and 'Description' are application metadata.
	// 'Assets' configures the asset server pointing at the frontend files.
	// 'Services' is the list of Go structs whose methods the frontend can call.
	wailsApp := application.New(application.Options{
		Name:        "CachePal",
		Description: "CachePal — a desktop assistant built with Go and Wails3",
		Services: []application.Service{
			application.NewService(&services.TaskService{}),
			application.NewService(&services.SettingsService{}),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	// Create a new window with the necessary options.
	// 'Title' is the title of the window.
	// 'Mac' options tailor the window when running on macOS.
	// 'BackgroundColour' is the background colour of the window.
	// 'URL' is the URL that will be loaded into the webview.
	wailsApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "CachePal",
		// DESIGN.md §5.1: default 1180x760, minimum 960x620.
		Width:     1180,
		Height:    760,
		MinWidth:  960,
		MinHeight: 620,
		Mac: application.MacWindow{
			// Must match the CSS --titlebar-h (44px) so the drag region lines up
			// with the HTML titlebar.
			InvisibleTitleBarHeight: 44,
			Backdrop:                application.MacBackdropTranslucent,
			TitleBar:                application.MacTitleBarHiddenInset,
		},
		// Matches the dark --bg token (#0d0f12).
		BackgroundColour: application.NewRGB(13, 15, 18),
		URL:              "/",
	})

	// Emit a "time" event every second so the frontend can display a live clock.
	go func() {
		for {
			now := time.Now().Format(time.RFC1123)
			wailsApp.Event.Emit("time", now)
			time.Sleep(time.Second)
		}
	}()

	// Run the application. This blocks until the application has been exited.
	err := wailsApp.Run()
	if err != nil {
		log.Fatal(err)
	}
}
