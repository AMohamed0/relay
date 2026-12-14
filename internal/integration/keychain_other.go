//go:build !darwin || !cgo

package integration

import "errors"

func readKey(string) string { return "" }
func editKey(string, bool) (bool, error) {
	return false, errors.New("credentials need the macOS Keychain")
}
