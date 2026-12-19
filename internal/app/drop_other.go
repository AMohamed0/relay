//go:build !darwin || !cgo

package app

import "github.com/wailsapp/wails/v3/pkg/application"

func installNativeDrop(_ *application.WebviewWindow, _ func(event string, data any)) {}
