//go:build !darwin || !cgo

package app

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/AMohamed0/relay/internal/desktop"
)

func installNativeDrop(*application.WebviewWindow, *desktop.Backend) {}
