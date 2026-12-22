//go:build !darwin || !cgo

package wallpaper

import (
	"errors"
	"unsafe"
)

func install(unsafe.Pointer) {}

func show(unsafe.Pointer, View, string) {}

func inspect(string, Kind) (Tone, error) {
	return Tone{}, errors.New("wallpapers are available only on a Mac")
}
