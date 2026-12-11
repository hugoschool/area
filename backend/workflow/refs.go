package workflow

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	templatePattern = regexp.MustCompile(`\{\{([^{}]*)\}\}`)
	pathPattern     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(?:\.[A-Za-z0-9_]+)*$`)
)

type DataRef struct {
	Raw  string
	Root string
	Path []string
}

func ParsePath(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("path is empty")
	}
	if !pathPattern.MatchString(raw) {
		return nil, fmt.Errorf("invalid path %q", raw)
	}
	return strings.Split(raw, "."), nil
}

func ParseTemplate(text string) ([]DataRef, error) {
	matches := templatePattern.FindAllStringSubmatchIndex(text, -1)
	openCount := strings.Count(text, "{{")
	closeCount := strings.Count(text, "}}")
	if openCount != closeCount || openCount != len(matches) {
		return nil, fmt.Errorf("invalid template syntax")
	}

	refs := make([]DataRef, 0, len(matches))
	for _, match := range matches {
		raw := text[match[0]:match[1]]
		content := strings.TrimSpace(text[match[2]:match[3]])
		path, err := ParsePath(content)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", raw, err)
		}
		refs = append(refs, DataRef{
			Raw:  raw,
			Root: path[0],
			Path: path[1:],
		})
	}
	return refs, nil
}

func LookupPath(data map[string]map[string]any, root string, path []string) (any, bool) {
	nodeData, ok := data[root]
	if !ok {
		return nil, false
	}

	var current any = nodeData
	for _, segment := range path {
		switch value := current.(type) {
		case map[string]any:
			next, exists := value[segment]
			if !exists {
				return nil, false
			}
			current = next
		case []any:
			index, err := strconv.Atoi(segment)
			if err != nil || index < 0 || index >= len(value) {
				return nil, false
			}
			current = value[index]
		default:
			return nil, false
		}
	}
	return current, true
}

func LookupRef(data map[string]map[string]any, ref DataRef) (any, bool) {
	return LookupPath(data, ref.Root, ref.Path)
}

func RenderTemplate(data map[string]map[string]any, text string) (string, error) {
	matches := templatePattern.FindAllStringSubmatchIndex(text, -1)
	openCount := strings.Count(text, "{{")
	closeCount := strings.Count(text, "}}")
	if openCount != closeCount || openCount != len(matches) {
		return "", fmt.Errorf("invalid template syntax")
	}
	if len(matches) == 0 {
		return text, nil
	}

	var out strings.Builder
	cursor := 0
	for _, match := range matches {
		out.WriteString(text[cursor:match[0]])
		content := strings.TrimSpace(text[match[2]:match[3]])
		path, err := ParsePath(content)
		if err != nil {
			return "", err
		}
		value, found := LookupPath(data, path[0], path[1:])
		if found {
			out.WriteString(stringifyTemplateValue(value))
		}
		cursor = match[1]
	}
	out.WriteString(text[cursor:])
	return out.String(), nil
}

func stringifyTemplateValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case bool:
		return strconv.FormatBool(typed)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(typed), 'f', -1, 32)
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	default:
		encoded, err := json.Marshal(value)
		if err != nil {
			return ""
		}
		return string(encoded)
	}
}

func RenderParams(data map[string]map[string]any, params map[string]any, skip ...string) (map[string]any, error) {
	if params == nil {
		return map[string]any{}, nil
	}
	skipKeys := make(map[string]bool, len(skip))
	for _, key := range skip {
		skipKeys[key] = true
	}
	rendered, err := renderValue(data, params, skipKeys)
	if err != nil {
		return nil, err
	}
	out, ok := rendered.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("parameters are not an object")
	}
	return out, nil
}

func renderValue(data map[string]map[string]any, value any, skip map[string]bool) (any, error) {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			if skip[key] {
				out[key] = item
				continue
			}
			rendered, err := renderValue(data, item, skip)
			if err != nil {
				return nil, err
			}
			out[key] = rendered
		}
		return out, nil
	case []any:
		out := make([]any, len(typed))
		for index, item := range typed {
			rendered, err := renderValue(data, item, skip)
			if err != nil {
				return nil, err
			}
			out[index] = rendered
		}
		return out, nil
	case string:
		return RenderTemplate(data, typed)
	default:
		return value, nil
	}
}
