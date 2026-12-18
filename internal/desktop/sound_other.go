//go:build !darwin || !cgo

package desktop

func playSoundFile(string, float32) error {
	return nil
}
