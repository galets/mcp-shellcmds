package shellcmds

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Command describes a single executable file discovered in the Commands Directory.
type Command struct {
	Name        string
	Path        string
	Dir         string
	Description string
	InputSchema map[string]any
	Timeout     time.Duration
	Spec        *CommandSpec
}

// DiscoverCommands resolves commandsDir to an absolute path, verifies it is an
// existing directory, and performs a single flat scan for non-hidden executable
// regular files (including symlinks resolving to one), loading any matching
// Sidecar Spec (.yaml or .yml).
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

	execCommands := make(map[string]string)
	var cmdOrder []string
	sidecars := make(map[string][]string)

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
		if !fi.Mode().IsRegular() {
			continue
		}

		if base, ok := stripSidecarExt(name); ok {
			sidecars[base] = append(sidecars[base], name)
			continue
		}

		if fi.Mode().Perm()&0o111 == 0 {
			continue
		}

		execCommands[name] = fullPath
		cmdOrder = append(cmdOrder, name)
	}

	sidecarBases := make([]string, 0, len(sidecars))
	for base := range sidecars {
		sidecarBases = append(sidecarBases, base)
	}
	sort.Strings(sidecarBases)
	for _, base := range sidecarBases {
		files := sidecars[base]
		if len(files) > 1 {
			return "", nil, fmt.Errorf("command %q has conflicting sidecar specs: %s", base, strings.Join(files, ", "))
		}
		if _, ok := execCommands[base]; !ok {
			return "", nil, fmt.Errorf("orphan sidecar spec %q has no matching executable command %q", files[0], base)
		}
	}

	commands := make([]Command, 0, len(cmdOrder))
	for _, name := range cmdOrder {
		fullPath := execCommands[name]
		embeddedYAML, hasEmbedded, err := readEmbeddedSpec(fullPath)
		if err != nil {
			return "", nil, fmt.Errorf("command %q: %w", name, err)
		}

		sidecarFiles, hasSidecar := sidecars[name]
		if hasEmbedded && hasSidecar {
			return "", nil, fmt.Errorf("command %q has both an embedded spec and a sidecar spec %q", name, sidecarFiles[0])
		}
		var (
			specData   []byte
			specOrigin string
		)
		switch {
		case hasSidecar:
			specPath := filepath.Join(absDir, sidecarFiles[0])
			specData, err = os.ReadFile(specPath)
			if err != nil {
				return "", nil, fmt.Errorf("read sidecar spec %q: %w", sidecarFiles[0], err)
			}
			specOrigin = fmt.Sprintf("sidecar spec %q", sidecarFiles[0])
		case hasEmbedded:
			specData = embeddedYAML
			specOrigin = "embedded spec"
		}

		if specOrigin != "" {
			spec, err := ParseSpec(name, specData)
			if err != nil {
				return "", nil, fmt.Errorf("%s: %w", specOrigin, err)
			}
			commands = append(commands, newSpecCommand(name, fullPath, absDir, spec))
			continue
		}
		commands = append(commands, newSpeclessCommand(name, fullPath, absDir))
	}

	return absDir, commands, nil
}

func stripSidecarExt(name string) (string, bool) {
	if base, ok := strings.CutSuffix(name, ".yaml"); ok && base != "" {
		return base, true
	}
	if base, ok := strings.CutSuffix(name, ".yml"); ok && base != "" {
		return base, true
	}
	return "", false
}

func newSpecCommand(name, path, dir string, spec *CommandSpec) Command {
	return Command{
		Name:        name,
		Path:        path,
		Dir:         dir,
		Description: spec.Description,
		InputSchema: spec.InputSchema(),
		Timeout:     spec.Timeout,
		Spec:        spec,
	}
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
				"stdin": stdinSchemaProperty(),
			},
			"additionalProperties": false,
		},
	}
}
