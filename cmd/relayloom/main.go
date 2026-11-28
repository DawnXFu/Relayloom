package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"

	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows"

	"relayloom/frontend"
	"relayloom/internal/infrastructure/sqlite"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() (err error) {
	localData, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return fmt.Errorf("locate local application data: %w", err)
	}
	workspace, err := sqlite.OpenWorkspace(context.Background(), filepath.Join(localData, "Relayloom-v2"))
	if err != nil {
		return fmt.Errorf("workspace startup refused: %w", err)
	}
	defer func() { err = errors.Join(err, workspace.Close()) }()
	profile, err := workspace.WebViewProfile()
	if err != nil {
		return fmt.Errorf("prepare WebView2 profile: %w", err)
	}
	app := application.New(application.Options{
		Name:    "Relayloom",
		Assets:  application.AssetOptions{Handler: application.BundledAssetFileServer(frontend.Assets)},
		Windows: application.WindowsOptions{WebviewUserDataPath: profile},
	})
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "Relayloom", Width: 1180, Height: 760, URL: "/",
	})
	return app.Run()
}
