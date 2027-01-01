package shellcmds

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
)

func stdinSchemaProperty() map[string]any {
	return map[string]any{
		"type":        "string",
		"description": "Text piped to the command's stdin",
	}
}

// InputSchema generates the MCP JSON Schema for this Command Spec.
func (s *CommandSpec) InputSchema() map[string]any {
	props := make(map[string]any, len(s.Params)+2)
	var required []string

	for _, p := range s.Params {
		prop := map[string]any{
			"type": string(p.Type),
		}
		if p.Description != "" {
			prop["description"] = p.Description
		}
		if len(p.Enum) > 0 {
			prop["enum"] = p.Enum
		}
		if p.HasDefault {
			prop["default"] = p.Default
		}
		props[p.Name] = prop
		if p.Required {
			required = append(required, p.Name)
		}
	}

	if s.Stdin {
		props["stdin"] = stdinSchemaProperty()
	}
	if s.ExtraArgs {
		props["args"] = map[string]any{
			"type":        "array",
			"items":       map[string]any{"type": "string"},
			"description": "Additional positional arguments passed after declared parameters",
		}
	}

	schema := map[string]any{
		"type":                 "object",
		"properties":           props,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

// BuildArgs validates raw JSON arguments against this Command Spec and returns
// the ordered argv slice (flags, then positionals, then trailing extra args)
// and optional stdin text.
func (s *CommandSpec) BuildArgs(rawArgs json.RawMessage) ([]string, string, error) {
	input := make(map[string]any)
	if len(rawArgs) > 0 {
		dec := json.NewDecoder(bytes.NewReader(rawArgs))
		dec.UseNumber()
		if err := dec.Decode(&input); err != nil {
			return nil, "", fmt.Errorf("invalid arguments: %w", err)
		}
		if input == nil {
			input = make(map[string]any)
		}
	}

	for key := range input {
		if key == "stdin" && s.Stdin {
			continue
		}
		if key == "args" && s.ExtraArgs {
			continue
		}
		if _, ok := s.paramsByKey[key]; !ok {
			if key == "stdin" && !s.Stdin {
				return nil, "", fmt.Errorf("stdin is not accepted by this command")
			}
			return nil, "", fmt.Errorf("unknown argument %q", key)
		}
	}

	var stdin string
	if s.Stdin {
		if raw, ok := input["stdin"]; ok {
			str, ok := raw.(string)
			if !ok {
				return nil, "", fmt.Errorf("stdin must be a string")
			}
			stdin = str
		}
	}

	var extra []string
	if s.ExtraArgs {
		if raw, ok := input["args"]; ok {
			slice, ok := raw.([]any)
			if !ok {
				return nil, "", fmt.Errorf("args must be an array of strings")
			}
			extra = make([]string, len(slice))
			for i, item := range slice {
				str, ok := item.(string)
				if !ok {
					return nil, "", fmt.Errorf("args[%d] must be a string", i)
				}
				extra[i] = str
			}
		}
	}

	var flags []string
	var positionals []string

	for _, p := range s.Params {
		raw, provided := input[p.Name]
		var (
			val any
			set bool
			err error
		)

		if provided {
			val, err = validateScalar(raw, p.Type, true)
			if err != nil {
				return nil, "", fmt.Errorf("param %q: %w", p.Name, err)
			}
			set = true
		} else if p.Required {
			return nil, "", fmt.Errorf("missing required param %q", p.Name)
		} else if p.HasDefault {
			val = p.Default
			set = true
		}

		if !set {
			continue
		}

		if len(p.Enum) > 0 && !slices.Contains(p.Enum, val) {
			return nil, "", fmt.Errorf("param %q value %v is not one of %v", p.Name, val, p.Enum)
		}

		if p.PassAs == PassAsFlag {
			if p.Type == ParamBoolean {
				if val.(bool) {
					flags = append(flags, "--"+p.Name)
				}
			} else {
				flags = append(flags, "--"+p.Name, formatScalar(val, p.Type))
			}
		} else {
			positionals = append(positionals, formatScalar(val, p.Type))
		}
	}

	argv := make([]string, 0, len(flags)+len(positionals)+len(extra))
	argv = append(argv, flags...)
	argv = append(argv, positionals...)
	argv = append(argv, extra...)
	return argv, stdin, nil
}
