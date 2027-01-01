package shellcmds

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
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
			norm, err := validateScalar(v, pt, false)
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
		norm, err := validateScalar(val, pt, false)
		if err != nil {
			return ParamSpec{}, fmt.Errorf("command %q: param %q invalid default value %v: %w", commandName, rp.Name, val, err)
		}
		if len(p.Enum) > 0 && !containsScalar(p.Enum, norm) {
			return ParamSpec{}, fmt.Errorf("command %q: param %q default value %v is not in enum %v", commandName, rp.Name, norm, p.Enum)
		}
		p.Default = norm
		p.HasDefault = true
	}

	return p, nil
}

// validateScalar normalizes and validates a scalar value from either YAML
// (fromJSON == false) or JSON decoded with UseNumber (fromJSON == true).
func validateScalar(v any, pt ParamType, fromJSON bool) (any, error) {
	switch pt {
	case ParamString:
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("expected string, got %T", v)
		}
		return s, nil
	case ParamBoolean:
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("expected boolean, got %T", v)
		}
		return b, nil
	case ParamInteger:
		if fromJSON {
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
		}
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
		if fromJSON {
			n, ok := v.(json.Number)
			if !ok {
				return nil, fmt.Errorf("expected number, got %T", v)
			}
			f, err := n.Float64()
			if err != nil {
				return nil, fmt.Errorf("expected number, got %s: %w", n.String(), err)
			}
			return f, nil
		}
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
	default:
		return nil, fmt.Errorf("unknown type %q", pt)
	}
}

func containsScalar(enum []any, val any) bool {
	return slices.Contains(enum, val)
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
