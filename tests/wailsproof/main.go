//go:build wailsproof

// Command wailsproof proves that a session change travels from Go to
// TypeScript as a typed Wails event. It opens no visible window: a hidden page
// listens through the generated types and reports back what it read, and this
// program prints each report as a line of JSON for the test that started it.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"log"
	"os"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/AMohamed0/relay/internal/desktop"
	"github.com/AMohamed0/relay/internal/storage"
)

//go:embed all:frontend/dist
var assets embed.FS

func init() {
	// What the page sends back: how many sessions it listed when it opened,
	// and each session change as it read it.
	application.RegisterEvent[int]("proof:ready")
	application.RegisterEvent[desktop.Session]("proof:seen")
}

func main() {
	socket, database := os.Getenv("RELAY_PROOF_SOCKET"), os.Getenv("RELAY_DB")
	if socket == "" || database == "" {
		log.Fatal("RELAY_PROOF_SOCKET and RELAY_DB must name a core and a database")
	}
	store, err := storage.Open(context.Background(), database)
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()
	backend := &desktop.Backend{Store: store, Socket: socket}
	sessions := &desktop.Sessions{Backend: backend}
	app := application.New(application.Options{
		Name:     "Relay typed event proof",
		Services: []application.Service{application.NewService(sessions)},
		Assets:   application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
		// No Dock icon and no menu bar: nothing of this shows on screen.
		Mac: application.MacOptions{ActivationPolicy: application.ActivationPolicyAccessory},
	})
	app.Window.NewWithOptions(application.WebviewWindowOptions{Hidden: true, URL: "/"})
	backend.Emit = func(event string, data any) { app.Event.Emit(event, data) }

	var printing sync.Mutex
	lines := json.NewEncoder(os.Stdout)
	print := func(line any) {
		printing.Lock()
		defer printing.Unlock()
		lines.Encode(line)
	}
	app.Event.On("proof:ready", func(e *application.CustomEvent) {
		print(map[string]any{"ready": e.Data})
	})
	app.Event.On("proof:seen", func(e *application.CustomEvent) {
		// Wails decodes the page's data into the registered Go type.
		session, typed := e.Data.(desktop.Session)
		print(map[string]any{"seen": session, "typed": typed})
	})
	go func() {
		print(map[string]any{"watch": desktop.Watch(app.Context(), sessions).Error()})
	}()
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
