package daemon

import (
	"fmt"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/multica-ai/multica/server/pkg/agent"
)

// allowedProvidersEnv opts a daemon into a provider allowlist. When unset the
// daemon discovers, registers, and runs every installed provider as before.
const allowedProvidersEnv = "MULTICA_DAEMON_ALLOWED_PROVIDERS"

// parseAllowedProviders validates a comma-separated allowlist. It fails closed:
// an empty value, an empty entry, an unknown provider ID, or a duplicate is an
// error rather than a silently wider or narrower policy.
func parseAllowedProviders(value string) (map[string]bool, error) {
	if strings.TrimSpace(value) == "" {
		return nil, fmt.Errorf("%s is set but empty", allowedProvidersEnv)
	}
	allowed := make(map[string]bool)
	for _, entry := range strings.Split(value, ",") {
		id := strings.TrimSpace(entry)
		if id == "" {
			return nil, fmt.Errorf("%s contains an empty entry", allowedProvidersEnv)
		}
		if !agent.IsSupportedType(id) && !agent.IsBuiltinRuntime(id) {
			return nil, fmt.Errorf("%s contains unknown provider %q", allowedProvidersEnv, id)
		}
		if allowed[id] {
			return nil, fmt.Errorf("%s contains duplicate provider %q", allowedProvidersEnv, id)
		}
		allowed[id] = true
	}
	return allowed, nil
}

// filterAllowedAgents returns the probed agents permitted by allowed, plus the
// sorted names it dropped. A nil allowlist returns the input unchanged.
func filterAllowedAgents(agents map[string]AgentEntry, allowed map[string]bool) (map[string]AgentEntry, []string) {
	if allowed == nil {
		return agents, nil
	}
	kept := make(map[string]AgentEntry, len(agents))
	var dropped []string
	for name, entry := range agents {
		if allowed[name] {
			kept[name] = entry
		} else {
			dropped = append(dropped, name)
		}
	}
	sort.Strings(dropped)
	return kept, dropped
}

func (d *Daemon) providerAllowed(provider string) bool {
	return d.cfg.AllowedProviders == nil || d.cfg.AllowedProviders[provider]
}

func (d *Daemon) validateAllowedProvider(provider string) error {
	if d.providerAllowed(provider) {
		return nil
	}
	return fmt.Errorf("provider %q is not allowed by daemon policy", provider)
}

// allowedProfileExecutable decides which executable a custom runtime profile
// may run as provider, and reports false when it may not run at all. With an
// allowlist set, a profile, or a per-machine path override, may only reach the
// executable discovered and pinned for that provider: either the pinned path
// itself, or a path that resolves to it the way discovery resolves commands
// (on Unix, an ordinary symlink to the pinned binary). The returned path is
// always the pinned one, so the checked and launched executables are the same.
// With no allowlist the path is returned unchanged.
func (d *Daemon) allowedProfileExecutable(provider, path string) (string, bool) {
	if d.cfg.AllowedProviders == nil {
		return path, true
	}
	pinned, ok := d.agents()[provider]
	if !ok || pinned.Path == "" || path == "" {
		return "", false
	}
	if sameExecutablePath(path, pinned.Path) || sameExecutablePath(discoveredExecutablePath(path), pinned.Path) {
		return pinned.Path, true
	}
	return "", false
}

func sameExecutablePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

const profileExecutableMismatch = "executable does not match the allowed provider"

func allowedProviderList(allowed map[string]bool) []string {
	if allowed == nil {
		return nil
	}
	list := make([]string, 0, len(allowed))
	for name := range allowed {
		list = append(list, name)
	}
	sort.Strings(list)
	return list
}
