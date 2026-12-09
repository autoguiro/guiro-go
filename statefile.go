package hangui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// stateFile is `serve-<port>.json` written by `hangui serve` (contracts.md
// §10.1).
type stateFile struct {
	URL      string `json:"url"`
	Port     int    `json:"port"`
	PID      int    `json:"pid"`
	Token    string `json:"token"`
	Version  string `json:"version"`
	Protocol int    `json:"protocol"`
}

// stateDir is where `hangui serve` keeps its state files.
func stateDir() string {
	if runtime.GOOS == "windows" {
		base := os.Getenv("LOCALAPPDATA")
		if base == "" {
			if home, err := os.UserHomeDir(); err == nil {
				base = filepath.Join(home, "AppData", "Local")
			}
		}
		return filepath.Join(base, "hangui", "run")
	}
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		return filepath.Join(d, "hangui")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("hangui-%d", os.Getuid()))
}

func stateFilePath(port int) string {
	return filepath.Join(stateDir(), fmt.Sprintf("serve-%d.json", port))
}

func readStateFile(path string) (*stateFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s stateFile
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &s, nil
}
