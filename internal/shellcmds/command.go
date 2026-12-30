package shellcmds

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Command describes a single executable file discovered in the Commands Directory.
type Command struct {
	Name        string
	Path        string
	Dir         string
	Description string
	InputSchema map[string]any
}

// DiscoverCommands resolves commandsDir to an absolute path, verifies it is an
// existing directory, and performs a single flat scan for non-hidden executable
// regular files (including symlinks resolving to one).
func DiscoverCommands(commandsDir string) (string, []Command, error) {
	absDir, err := filepath.Abs(commandsDir)
	if err != nil {
		return "", nil, fmt.Errorf("resolve commands directory %q: %w", commandsDir, err)
	}

	info, err := os.Stat(absDir)
	if err != nil {
		return "", nil, fmt.Errorf("stat commands directory %q: %w", absDir, err)
	}
	if !info.IsDir() {
		return "", nil, fmt.Errorf("commands path %q is not a directory", absDir)
	}

	entries, err := os.ReadDir(absDir)
	if err != nil {
		return "", nil, fmt.Errorf("read commands directory %q: %w", absDir, err)
	}

	var commands []Command
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}

		fullPath := filepath.Join(absDir, name)
		fi, err := os.Stat(fullPath)
		if err != nil {
			continue
		}
		if !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 {
			continue
		}

		commands = append(commands, newSpeclessCommand(name, fullPath, absDir))
	}

	return absDir, commands, nil
}

func newSpeclessCommand(name, path, dir string) Command {
	return Command{
		Name:        name,
		Path:        path,
		Dir:         dir,
		Description: "Execute command " + name,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"args": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "Positional arguments passed to the command in order",
				},
				"stdin": map[string]any{
					"type":        "string",
					"description": "Text piped to the command's stdin",
				},
			},
			"additionalProperties": false,
		},
	}
}
