package shellcmds

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// ParamType is the JSON Schema scalar type for a Command Spec parameter.
type ParamType string

const (
	ParamString  ParamType = "string"
	ParamInteger ParamType = "integer"
	ParamNumber  ParamType = "number"
	ParamBoolean ParamType = "boolean"
)

// PassAs controls how a Command Spec parameter is serialized into argv.
type PassAs string

const (
	PassAsFlag       PassAs = "flag"
	PassAsPositional PassAs = "positional"
)

// ParamSpec describes a single typed parameter in a Command Spec.
type ParamSpec struct {
	Name        string
	Type        ParamType
	Description string
	Required    bool
	Enum        []any
	Default     any
	HasDefault  bool
	PassAs      PassAs
}

// CommandSpec is the validated, unified YAML representation of a Command's
// metadata, shared by both Sidecar Specs and Embedded Specs.
type CommandSpec struct {
	Description string
	Stdin       bool
	Timeout     time.Duration
	ExtraArgs   bool
	Params      []ParamSpec
	paramsByKey map[string]ParamSpec
}

type rawCommandSpec struct {
	Description string         `yaml:"description"`
	Stdin       bool           `yaml:"stdin"`
	Timeout     string         `yaml:"timeout"`
	ExtraArgs   bool           `yaml:"extra_args"`
	Params      []rawParamSpec `yaml:"params"`
}

type rawParamSpec struct {
	Name        string    `yaml:"name"`
	Type        string    `yaml:"type"`
	Description string    `yaml:"description"`
	Required    bool      `yaml:"required"`
	Enum        []any     `yaml:"enum"`
	Default     yaml.Node `yaml:"default"`
	PassAs      string    `yaml:"pass_as"`
}

const embeddedSpecDelimiter = "# ---"

func readEmbeddedSpec(path string) ([]byte, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	return extractEmbeddedSpec(f)
}

// extractEmbeddedSpec extracts an Embedded Spec YAML block bounded by `# ---`
// comment delimiters appearing immediately after an optional `#!` shebang line
// and optional blank lines. Each line inside the block has its leading `#` and
// at most one following space stripped.
func extractEmbeddedSpec(r io.Reader) ([]byte, bool, error) {
	br := bufio.NewReader(r)

	// Bail out early on binary files or scripts that do not start with a
	// comment, shebang, or whitespace, avoiding an unbounded ReadString('\n').
	peek, err := br.Peek(1)
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil, false, nil
		}
		return nil, false, err
	}
	switch peek[0] {
	case '#', ' ', '\t', '\r', '\n':
	default:
		return nil, false, nil
	}

	readLine := func() (string, bool, error) {
		line, err := br.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", false, err
		}
		if errors.Is(err, io.EOF) && line == "" {
			return "", true, nil
		}
		line = strings.TrimSuffix(line, "\n")
		line = strings.TrimSuffix(line, "\r")
		return line, false, nil
	}

	line, eof, err := readLine()
	if err != nil || eof {
		return nil, false, err
	}

	// Skip optional shebang line.
	if strings.HasPrefix(line, "#!") {
		line, eof, err = readLine()
		if err != nil || eof {
			return nil, false, err
		}
	}

	// Skip optional blank lines before the opening delimiter.
	for strings.TrimSpace(line) == "" {
		line, eof, err = readLine()
		if err != nil || eof {
			return nil, false, err
		}
	}

	if strings.TrimRight(line, " \t") != embeddedSpecDelimiter {
		return nil, false, nil
	}

	var yamlLines []string
	for {
		line, eof, err = readLine()
		if err != nil {
			return nil, true, err
		}
		if eof {
			return nil, true, fmt.Errorf("unclosed embedded spec delimiter %q", embeddedSpecDelimiter)
		}
		if strings.TrimRight(line, " \t") == embeddedSpecDelimiter {
			return []byte(strings.Join(yamlLines, "\n")), true, nil
		}
		if after, ok := strings.CutPrefix(line, "#"); ok {
			line = strings.TrimPrefix(after, " ")
		}
		yamlLines = append(yamlLines, line)
	}
}

// ParseSpec decodes and validates a YAML Command Spec for commandName.
func ParseSpec(commandName string, data []byte) (*CommandSpec, error) {
	var raw rawCommandSpec
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&raw); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parse spec for command %q: %w", commandName, err)
	}

	spec := &CommandSpec{
		Description: raw.Description,
		Stdin:       raw.Stdin,
		ExtraArgs:   raw.ExtraArgs,
		paramsByKey: make(map[string]ParamSpec, len(raw.Params)),
	}
	if spec.Description == "" {
		spec.Description = "Execute command " + commandName
	}

	if raw.Timeout != "" {
		d, err := time.ParseDuration(raw.Timeout)
		if err != nil {
			return nil, fmt.Errorf("command %q: invalid timeout %q: %w", commandName, raw.Timeout, err)
		}
		if d <= 0 {
			return nil, fmt.Errorf("command %q: timeout %q must be greater than 0", commandName, raw.Timeout)
		}
		spec.Timeout = d
	}

	for i, rp := range raw.Params {
		p, err := validateParamSpec(commandName, i, rp, spec.paramsByKey)
		if err != nil {
			return nil, err
		}
		if p.Name == "stdin" && spec.Stdin {
			return nil, fmt.Errorf("command %q: param name %q is reserved when stdin is enabled", commandName, p.Name)
		}
		if p.Name == "args" && spec.ExtraArgs {
			return nil, fmt.Errorf("command %q: param name %q is reserved when extra_args is enabled", commandName, p.Name)
		}
		spec.Params = append(spec.Params, p)
		spec.paramsByKey[p.Name] = p
	}

	return spec, nil
}

func validateParamSpec(commandName string, index int, rp rawParamSpec, seen map[string]ParamSpec) (ParamSpec, error) {
	if rp.Name == "" {
		return ParamSpec{}, fmt.Errorf("command %q: param[%d] missing required name", commandName, index)
	}
	if _, dup := seen[rp.Name]; dup {
		return ParamSpec{}, fmt.Errorf("command %q: duplicate param name %q", commandName, rp.Name)
	}

	pt := ParamType(rp.Type)
	switch pt {
	case ParamString, ParamInteger, ParamNumber, ParamBoolean:
	default:
		return ParamSpec{}, fmt.Errorf("command %q: param %q has invalid type %q", commandName, rp.Name, rp.Type)
	}

	pa := PassAs(rp.PassAs)
	switch pa {
	case "":
		pa = PassAsFlag
	case PassAsFlag, PassAsPositional:
	default:
		return ParamSpec{}, fmt.Errorf("command %q: param %q has invalid pass_as %q", commandName, rp.Name, rp.PassAs)
	}

	p := ParamSpec{
		Name:        rp.Name,
		Type:        pt,
		Description: rp.Description,
		Required:    rp.Required,
		PassAs:      pa,
	}

	if len(rp.Enum) > 0 {
		p.Enum = make([]any, 0, len(rp.Enum))
		for _, v := range rp.Enum {
			norm, err := validateYAMLScalar(v, pt)
			if err != nil {
				return ParamSpec{}, fmt.Errorf("command %q: param %q invalid enum value %v: %w", commandName, rp.Name, v, err)
			}
			p.Enum = append(p.Enum, norm)
		}
	}

	if rp.Default.Kind != 0 {
		var val any
		if err := rp.Default.Decode(&val); err != nil {
			return ParamSpec{}, fmt.Errorf("command %q: param %q invalid default: %w", commandName, rp.Name, err)
		}
		norm, err := validateYAMLScalar(val, pt)
		if err != nil {
			return ParamSpec{}, fmt.Errorf("command %q: param %q invalid default value %v: %w", commandName, rp.Name, val, err)
		}
		if len(p.Enum) > 0 && !containsScalar(p.Enum, norm, pt) {
			return ParamSpec{}, fmt.Errorf("command %q: param %q default value %v is not in enum %v", commandName, rp.Name, norm, p.Enum)
		}
		p.Default = norm
		p.HasDefault = true
	}

	return p, nil
}

func validateYAMLScalar(v any, pt ParamType) (any, error) {
	switch pt {
	case ParamString:
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("expected string, got %T", v)
		}
		return s, nil
	case ParamInteger:
		switch n := v.(type) {
		case int:
			return int64(n), nil
		case int64:
			return n, nil
		case uint64:
			if n > math.MaxInt64 {
				return nil, fmt.Errorf("integer %d overflows int64", n)
			}
			return int64(n), nil
		default:
			return nil, fmt.Errorf("expected integer, got %T", v)
		}
	case ParamNumber:
		switch n := v.(type) {
		case int:
			return float64(n), nil
		case int64:
			return float64(n), nil
		case uint64:
			return float64(n), nil
		case float64:
			return n, nil
		default:
			return nil, fmt.Errorf("expected number, got %T", v)
		}
	case ParamBoolean:
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("expected boolean, got %T", v)
		}
		return b, nil
	default:
		return nil, fmt.Errorf("unknown type %q", pt)
	}
}

func containsScalar(enum []any, val any, pt ParamType) bool {
	for _, item := range enum {
		switch pt {
		case ParamString:
			if item.(string) == val.(string) {
				return true
			}
		case ParamInteger:
			if item.(int64) == val.(int64) {
				return true
			}
		case ParamNumber:
			if item.(float64) == val.(float64) {
				return true
			}
		case ParamBoolean:
			if item.(bool) == val.(bool) {
				return true
			}
		}
	}
	return false
}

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
			val, err = validateJSONValue(raw, p.Type)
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

		if len(p.Enum) > 0 && !containsScalar(p.Enum, val, p.Type) {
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

func validateJSONValue(v any, pt ParamType) (any, error) {
	switch pt {
	case ParamString:
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("expected string, got %T", v)
		}
		return s, nil
	case ParamInteger:
		n, ok := v.(json.Number)
		if !ok {
			return nil, fmt.Errorf("expected integer, got %T", v)
		}
		raw := n.String()
		if strings.ContainsAny(raw, ".eE") {
			return nil, fmt.Errorf("expected integer, got %s", raw)
		}
		i, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("expected integer, got %s: %w", raw, err)
		}
		return i, nil
	case ParamNumber:
		n, ok := v.(json.Number)
		if !ok {
			return nil, fmt.Errorf("expected number, got %T", v)
		}
		f, err := n.Float64()
		if err != nil {
			return nil, fmt.Errorf("expected number, got %s: %w", n.String(), err)
		}
		return f, nil
	case ParamBoolean:
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("expected boolean, got %T", v)
		}
		return b, nil
	default:
		return nil, fmt.Errorf("unknown type %q", pt)
	}
}

func formatScalar(val any, pt ParamType) string {
	switch pt {
	case ParamString:
		return val.(string)
	case ParamInteger:
		return strconv.FormatInt(val.(int64), 10)
	case ParamNumber:
		return strconv.FormatFloat(val.(float64), 'f', -1, 64)
	case ParamBoolean:
		return strconv.FormatBool(val.(bool))
	default:
		return fmt.Sprint(val)
	}
}
