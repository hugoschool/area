package workflow

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

func ValidateParams(defs []Param, params map[string]any) []string {
	var problems []string
	if params == nil {
		params = map[string]any{}
	}

	known := make(map[string]bool, len(defs))
	for _, def := range defs {
		known[def.Key] = true
		value, present := params[def.Key]

		if !present || value == nil {
			if def.Required {
				problems = append(problems, fmt.Sprintf("parameter %q is required", def.Key))
			}
			continue
		}

		switch def.Type {
		case ParamString, ParamText, ParamURL, ParamSelect:
			text, ok := value.(string)
			if !ok {
				problems = append(problems, fmt.Sprintf("parameter %q must be a string", def.Key))
				continue
			}
			if def.Required && strings.TrimSpace(text) == "" {
				problems = append(problems, fmt.Sprintf("parameter %q is required", def.Key))
			}
			if def.Format == ParamFormatCron && strings.TrimSpace(text) != "" {
				if _, err := ParseCron(text); err != nil {
					problems = append(problems, fmt.Sprintf("parameter %q: %v", def.Key, err))
				}
			}
			if def.Type == ParamURL && text != "" {
				if strings.Contains(text, "{{") {
					problems = append(problems, fmt.Sprintf("parameter %q must be a static URL without references", def.Key))
					continue
				}
				if err := validateURL(text); err != nil {
					problems = append(problems, fmt.Sprintf("parameter %q: %v", def.Key, err))
				}
			}
			if def.Type == ParamSelect && text != "" {
				valid := false
				for _, option := range def.Options {
					if option.Value == text {
						valid = true
						break
					}
				}
				if !valid {
					problems = append(problems, fmt.Sprintf("parameter %q has unsupported value %q", def.Key, text))
				}
			}
		case ParamNumber:
			number, ok := numberValue(value)
			if !ok {
				problems = append(problems, fmt.Sprintf("parameter %q must be a number", def.Key))
				continue
			}
			if def.Min != nil && number < *def.Min {
				problems = append(problems, fmt.Sprintf("parameter %q must be at least %v", def.Key, *def.Min))
			}
			if def.Max != nil && number > *def.Max {
				problems = append(problems, fmt.Sprintf("parameter %q must be at most %v", def.Key, *def.Max))
			}
		case ParamBoolean:
			if _, ok := value.(bool); !ok {
				problems = append(problems, fmt.Sprintf("parameter %q must be a boolean", def.Key))
			}
		case ParamJSON:
			// Any JSON value is valid.
		}
	}

	for key := range params {
		if !known[key] {
			problems = append(problems, fmt.Sprintf("unknown parameter %q", key))
		}
	}

	return problems
}

func ApplyDefaults(defs []Param, params map[string]any) map[string]any {
	out := make(map[string]any, len(params)+len(defs))
	for key, value := range params {
		out[key] = value
	}
	for _, def := range defs {
		if _, present := out[def.Key]; !present && def.Default != nil {
			out[def.Key] = def.Default
		}
	}
	return out
}

func numberValue(value any) (float64, bool) {
	switch number := value.(type) {
	case float64:
		return number, true
	case float32:
		return float64(number), true
	case int:
		return float64(number), true
	case int32:
		return float64(number), true
	case int64:
		return float64(number), true
	case uint:
		return float64(number), true
	case uint32:
		return float64(number), true
	case uint64:
		return float64(number), true
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(number), 64)
		return parsed, err == nil
	default:
		return 0, false
	}
}

func validateURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("unsupported URL scheme %q", parsed.Scheme)
	}
	if parsed.Host == "" {
		return fmt.Errorf("URL has no host")
	}
	return nil
}
