package td

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// DataSchema preserves the open vocabulary of a WoT data schema.
type DataSchema struct {
	Object
}

// Validate checks the definition against the official TD 1.1 schema.
func (s DataSchema) Validate() error {
	return ValidateDataSchema(s.Object)
}

// ValidateValue checks a JSON-serializable value against the standard TD
// structural constraints. Extension terms, semantic annotations, format,
// contentEncoding, contentMediaType and read/write access are not evaluated.
func (s DataSchema) ValidateValue(value any) error {
	if err := s.Validate(); err != nil {
		return err
	}
	projected, err := projectDataSchema(s.Object, 0)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(projected)
	if err != nil {
		return err
	}
	c := offlineCompiler()
	const id = "https://wot.invalid/data-schema"
	if err := c.AddResource(id, bytes.NewReader(raw)); err != nil {
		return err
	}
	compiled, err := c.Compile(id)
	if err != nil {
		return err
	}
	input, err := json.Marshal(value)
	if err != nil {
		return err
	}
	decoded, err := decodeValue(input)
	if err != nil {
		return err
	}
	return compiled.Validate(decoded)
}

// Only copy recognized WoT constraints; never interpret arbitrary JSON
// Schema extension keywords such as $ref, $schema or $id from a remote TD.
func projectDataSchema(o Object, depth int) (Object, error) {
	if depth > 64 {
		return nil, fmt.Errorf("td: data schema nesting exceeds 64")
	}
	out := make(Object)
	for _, name := range []string{
		"type", "enum", "const", "minimum", "maximum",
		"exclusiveMinimum", "exclusiveMaximum", "multipleOf",
		"minLength", "maxLength", "minItems", "maxItems", "required",
	} {
		if raw, ok := o[name]; ok {
			out[name] = raw
		}
	}
	for _, name := range []string{"oneOf", "items"} {
		raw, ok := o[name]
		if !ok {
			continue
		}
		if name == "items" {
			var child Object
			if err := json.Unmarshal(raw, &child); err == nil && child != nil {
				p, err := projectDataSchema(child, depth+1)
				if err != nil {
					return nil, err
				}
				if err := out.Set(name, p); err != nil {
					return nil, err
				}
				continue
			}
		}
		var children []Object
		if err := json.Unmarshal(raw, &children); err != nil {
			return nil, err
		}
		for i, child := range children {
			p, err := projectDataSchema(child, depth+1)
			if err != nil {
				return nil, err
			}
			children[i] = p
		}
		if err := out.Set(name, children); err != nil {
			return nil, err
		}
	}
	if raw, ok := o["properties"]; ok {
		var children map[string]Object
		if err := json.Unmarshal(raw, &children); err != nil {
			return nil, err
		}
		for name, child := range children {
			p, err := projectDataSchema(child, depth+1)
			if err != nil {
				return nil, err
			}
			children[name] = p
		}
		if err := out.Set("properties", children); err != nil {
			return nil, err
		}
	}
	return out, nil
}
