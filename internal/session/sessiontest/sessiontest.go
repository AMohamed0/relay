// Package sessiontest helps tests start sessions without a real provider.
package sessiontest

// Direct is a session.Launcher's Host for tests. It starts the program the
// launcher found for the provider by itself, with no host around it. A test's
// stand-in for a provider is a small program that reports its own status to
// the core, which is what a host does for a real one.
func Direct(_ string, flags []string) []string {
	for i, flag := range flags {
		if flag == "--executable" && i+1 < len(flags) {
			return []string{flags[i+1]}
		}
	}
	return nil
}
