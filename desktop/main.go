// Command desktop is the Probatio desktop app: the web UI in a native window, with its own Probatio server.
//
// The window loads the UI embedded in the binary. Its /api requests are forwarded by Go to the server: by
// default the probatio-server binary shipped next to the app, or any other one the user picks. The server
// needs no CORS and the UI is the same code as in the browser.
//
//	PROBATIO_SERVER          server for this start, instead of the saved one
//	FRONTEND_DEVSERVER_URL   load the UI from Vite (development builds only)
package main

import (
	"embed"
	"log"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// version is set at build time with -ldflags "-X main.version=…".
var version = "dev"

//go:embed all:assets
var assets embed.FS

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	config := configPath()
	backend, err := newBackend(config, os.Getenv("PROBATIO_SERVER"), findLocalServer(filepath.Dir(config)))
	if err != nil {
		logger.Warn("settings", "err", err)
	}
	desktop := &Desktop{backend: backend}
	var app *application.App
	var window application.Window
	app = application.New(application.Options{
		Name:        "Probatio",
		Description: "DRC says it's legal. Probatio says if it works.",
		Logger:      logger,
		Services:    []application.Service{application.NewService(desktop)},
		Assets: application.AssetOptions{
			Handler:        application.BundledAssetFileServer(assets),
			Middleware:     backend.middleware,
			DisableLogging: true,
		},
		// Two copies would run two servers on one database.
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "app.probatio.desktop",
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				if window != nil {
					window.Restore()
					window.Focus()
				}
			},
		},
		Mac: application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
	})
	desktop.serial = newSerialBridge(func(name string, data any) { app.Event.Emit(name, data) })
	desktop.pickSavePath = func(name string) (string, error) {
		return app.Dialog.SaveFile().SetFilename(name).CanCreateDirectories(true).PromptForSingleSelection()
	}
	app.Menu.Set(application.DefaultApplicationMenu())
	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:              "Probatio",
		Width:              1360,
		Height:             900,
		MinWidth:           900,
		MinHeight:          600,
		URL:                "/",
		BackgroundColour:   application.NewRGB(248, 250, 252),
		UseApplicationMenu: true,
	})
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
