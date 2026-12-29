package teamaccess

import "os"

// Keep forge credentials out of the default environment inherited by Git,
// hooks, agents and plugin managers. Capture once before CLI dispatch.
var forgeToken string

func CaptureCredentials() error {
	forgeToken = os.Getenv("FORGEJO_TOKEN")
	return os.Unsetenv("FORGEJO_TOKEN")
}

// A Crit daemon is a fresh copy of the same executable. Its entry point
// removes the variable again before starting any tools.
func WithForgeCredential(env []string) []string {
	if forgeToken != "" {
		return append(env, "FORGEJO_TOKEN="+forgeToken)
	}
	return env
}
