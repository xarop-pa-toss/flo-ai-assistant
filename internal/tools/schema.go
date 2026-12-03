package tools

import (
	"encoding/json"
	"fmt"
	"strings"

	"google.golang.org/genai"
)

const maxSchemaDepth = 32

// validateSchema checks a small, deliberately strict JSON Schema subset. It
// covers the contract shape used by the adapters: object properties, required
// keys, primitive/array/object types, enums, and numeric bounds. Unknown
// keywords are ignored.
func validateSchema(schema map[string]any, raw json.RawMessage) error {
	if len(schema) == 0 {
		return nil
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return fmt.Errorf("input must be valid JSON: %w", err)
	}
	return validateSchemaValue(schema, value, "input", 0)
}

func validateSchemaValue(schema map[string]any, value any, path string, depth int) error {
	if depth > maxSchemaDepth {
		return fmt.Errorf("%s: schema nesting too deep", path)
	}
	if schema == nil {
		return nil
	}
	if enum, ok := schema["enum"].([]any); ok && len(enum) > 0 {
		matched := false
		for _, candidate := range enum {
			if fmt.Sprint(candidate) == fmt.Sprint(value) {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("%s must be one of %v", path, enum)
		}
	}
	want, _ := schema["type"].(string)
	switch strings.ToLower(want) {
	case "", "any":
		return nil
	case "object":
		obj, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("%s must be an object", path)
		}
		if required, ok := schema["required"].([]any); ok {
			for _, field := range required {
				name, _ := field.(string)
				if name == "" {
					continue
				}
				if _, present := obj[name]; !present {
					return fmt.Errorf("%s.%s is required", path, name)
				}
			}
		}
		properties, _ := schema["properties"].(map[string]any)
		for name, rawProp := range properties {
			prop, ok := rawProp.(map[string]any)
			if !ok {
				continue
			}
			child, present := obj[name]
			if !present {
				continue
			}
			if err := validateSchemaValue(prop, child, path+"."+name, depth+1); err != nil {
				return err
			}
		}
		return nil
	case "array":
		items, ok := value.([]any)
		if !ok {
			return fmt.Errorf("%s must be an array", path)
		}
		itemSchema, _ := schema["items"].(map[string]any)
		if itemSchema == nil {
			return nil
		}
		for i, item := range items {
			if err := validateSchemaValue(itemSchema, item, fmt.Sprintf("%s[%d]", path, i), depth+1); err != nil {
				return err
			}
		}
		return nil
	case "string":
		if _, ok := value.(string); !ok {
			return fmt.Errorf("%s must be a string", path)
		}
	case "number":
		switch value.(type) {
		case float64, float32, int, int64, json.Number:
		default:
			return fmt.Errorf("%s must be a number", path)
		}
	case "integer":
		number, ok := value.(float64)
		if !ok || number != float64(int64(number)) {
			return fmt.Errorf("%s must be an integer", path)
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return fmt.Errorf("%s must be a boolean", path)
		}
	case "null":
		if value != nil {
			return fmt.Errorf("%s must be null", path)
		}
	default:
		return fmt.Errorf("%s: unsupported schema type %q", path, want)
	}

	if minimum, ok := numeric(schema["minimum"]); ok {
		number, ok := numeric(value)
		if ok && number < minimum {
			return fmt.Errorf("%s must be at least %v", path, minimum)
		}
	}
	if maximum, ok := numeric(schema["maximum"]); ok {
		number, ok := numeric(value)
		if ok && number > maximum {
			return fmt.Errorf("%s must be at most %v", path, maximum)
		}
	}
	return nil
}

func numeric(value any) (float64, bool) {
	switch number := value.(type) {
	case float64:
		return number, true
	case float32:
		return float64(number), true
	case int:
		return float64(number), true
	case int64:
		return float64(number), true
	case json.Number:
		parsed, err := number.Float64()
		return parsed, err == nil
	default:
		return 0, false
	}
}

// schemaToGenai converts the registry's JSON-Schema-ish map into the SDK type.
func schemaToGenai(schema map[string]any) *genai.Schema {
	if len(schema) == 0 {
		return nil
	}
	out := &genai.Schema{}
	if description, ok := schema["description"].(string); ok {
		out.Description = description
	}
	if format, ok := schema["format"].(string); ok {
		out.Format = format
	}
	if title, ok := schema["title"].(string); ok {
		out.Title = title
	}
	if nullable, ok := schema["nullable"].(bool); ok {
		out.Nullable = &nullable
	}
	if enum, ok := schema["enum"].([]any); ok {
		for _, item := range enum {
			if text, ok := item.(string); ok {
				out.Enum = append(out.Enum, text)
			}
		}
	}
	if minimum, ok := numeric(schema["minimum"]); ok {
		out.Minimum = &minimum
	}
	if maximum, ok := numeric(schema["maximum"]); ok {
		out.Maximum = &maximum
	}

	switch strings.ToLower(stringOrEmpty(schema["type"])) {
	case "object":
		out.Type = genai.TypeObject
		if required, ok := schema["required"].([]any); ok {
			for _, item := range required {
				if name, ok := item.(string); ok {
					out.Required = append(out.Required, name)
				}
			}
		}
		if properties, ok := schema["properties"].(map[string]any); ok {
			out.Properties = make(map[string]*genai.Schema, len(properties))
			for name, rawProp := range properties {
				prop, ok := rawProp.(map[string]any)
				if !ok {
					continue
				}
				out.Properties[name] = schemaToGenai(prop)
			}
		}
	case "array":
		out.Type = genai.TypeArray
		if items, ok := schema["items"].(map[string]any); ok {
			out.Items = schemaToGenai(items)
		}
	case "string":
		out.Type = genai.TypeString
	case "number":
		out.Type = genai.TypeNumber
	case "integer":
		out.Type = genai.TypeInteger
	case "boolean":
		out.Type = genai.TypeBoolean
	case "null":
		out.Type = genai.TypeNULL
	}
	return out
}

func stringOrEmpty(value any) string {
	text, _ := value.(string)
	return text
}
