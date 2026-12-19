package terminal

import (
	"fmt"
	"os"
	"sort"
	"strings"
)

// AuthTokenEnv is the HTTP bearer token; it never reaches spawned shells.
const AuthTokenEnv = "TERMINAL_USE_HTTP_TOKEN"

// Config describes a terminal process. A nil Command starts an interactive
// shell; a non-nil Command runs through that shell and exits.
type Config struct {
	Shell      string
	Command    *string
	Cwd        string
	Env        map[string]string
	Login      bool
	Cols       int
	Rows       int
	Scrollback int
	Theme      string
}

func childEnv(overrides map[string]string) ([]string, error) {
	keys := make([]string, 0, len(overrides))
	for key, value := range overrides {
		if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, '\x00') {
			return nil, fmt.Errorf("invalid environment variable %q", key)
		}
		if strings.EqualFold(key, AuthTokenEnv) {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	env := os.Environ()
	filtered := make([]string, 0, len(env)+len(keys))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if strings.EqualFold(key, AuthTokenEnv) {
			continue
		}
		filtered = append(filtered, entry)
	}
	for _, key := range keys {
		filtered = append(filtered, key+"="+overrides[key])
	}
	return filtered, nil
}
