package main

import (
	"embed"
	"errors"
	"log"
	"os"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/icons"
)

//go:embed dist
var assets embed.FS

type Payload struct {
	Revision string `json:"revision"`
}

type Probe struct{}

func (p *Probe) Echo(value Payload) (Payload, error) {
	if value.Revision != "9007199254740993" {
		return Payload{}, errors.New("invalid synthetic revision")
	}
	application.Get().Event.Emit("spike:echo", value)
	return value, nil
}

func (p *Probe) Record(result string) {
	if result == "binding-event-error-pass" {
		log.Print(result)
	}
}

func (p *Probe) Dialog() (bool, error) {
	path, err := application.Get().Dialog.OpenFile().PromptForSingleSelection()
	return path != "", err
}

func main() {
	var window *application.WebviewWindow
	application.RegisterEvent[Payload]("spike:echo")
	app := application.New(application.Options{
		Name:        "Relayloom G3 Spike",
		Description: "Isolated binding and shell experiment",
		Services:    []application.Service{application.NewService(&Probe{})},
		Assets:      application.AssetOptions{Handler: application.BundledAssetFileServer(assets)},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "dev.relayloom.g3.spike.20261128",
			OnSecondInstanceLaunch: func(_ application.SecondInstanceData) {
				log.Print("second-instance-received")
				window.Show()
				window.Focus()
			},
		},
	})
	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "Relayloom G3 Spike", Width: 600, Height: 320, URL: "/",
	})
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		log.Print("window-hidden")
		window.Hide()
		e.Cancel()
	})
	tray := app.SystemTray.New().SetIcon(icons.SystrayMacTemplate)
	menu := app.NewMenu()
	menu.Add("Show").OnClick(func(_ *application.Context) { window.Show() })
	menu.Add("Quit").OnClick(func(_ *application.Context) { app.Quit() })
	tray.SetMenu(menu)
	if err := app.Run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
