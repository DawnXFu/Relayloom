package main

import (
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/frontend"
)

func main() {
	app := application.New(application.Options{
		Name:   "Relayloom",
		Assets: application.AssetOptions{Handler: application.BundledAssetFileServer(frontend.Assets)},
	})
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "Relayloom", Width: 1180, Height: 760, URL: "/",
	})
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
