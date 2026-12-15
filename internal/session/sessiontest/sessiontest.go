// Package sessiontest helps tests start sessions without a real provider.
package sessiontest

// Direct is a session.Launcher's Host for tests. It starts the program the
// launcher found for the provider by itself, with no host around it, and
// hands it what the host would have been told: the mode, the model, the
// thinking level and the conversation to carry on. A test's stand-in for a
// provider is a small program that reports its own status to the core, which
// is what a host does for a real one.
func Direct(_ string, flags []string) []string {
	argv := []string{""}
	for i := 0; i < len(flags); i++ {
		if flags[i] == "--executable" && i+1 < len(flags) {
			argv[0] = flags[i+1]
			i++
			continue
		}
		argv = append(argv, flags[i])
	}
	return argv
}
