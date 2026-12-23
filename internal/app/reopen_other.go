//go:build !darwin

package app

func reopenInstalled(home, support string) (bool, error) { return false, nil }
