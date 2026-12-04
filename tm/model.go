// Package tm supports W3C Thing Model 1.1 templates and basic instantiation.
package tm

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/lsongdev/wot-go/td"
	"github.com/santhosh-tekuri/jsonschema/v5"
)

const MediaType = "application/tm+json"
const ModelType = "tm:ThingModel"
const schemaID = "https://raw.githubusercontent.com/w3c/wot-thing-description/main/validation/tm-json-schema-validation.json"

//go:embed schemas/tm-1.1.json
var officialSchema []byte

type Model struct {
	td.Object
}

func Parse(raw []byte) (*Model, error) {
	o, err := td.DecodeObject(raw)
	if err != nil {
		return nil, err
	}
	return &Model{Object: o}, nil
}

func (m Model) MarshalJSON() ([]byte, error) {
	return json.Marshal(m.Object)
}

func (m *Model) UnmarshalJSON(raw []byte) error {
	o, err := td.DecodeObject(raw)
	if err != nil {
		return err
	}
	m.Object = o
	return nil
}

var compiled = sync.OnceValues(func() (*jsonschema.Schema, error) {
	c := jsonschema.NewCompiler()
	c.Draft = jsonschema.Draft7
	c.LoadURL = func(uri string) (io.ReadCloser, error) {
		return nil, fmt.Errorf("tm: external schema loading disabled: %s", uri)
	}
	if err := c.AddResource(schemaID, bytes.NewReader(officialSchema)); err != nil {
		return nil, err
	}
	return c.Compile(schemaID)
})

// Validate checks the official TM schema, not complete model semantics.
func (m Model) Validate() error {
	raw, err := json.Marshal(m.Object)
	if err != nil {
		return err
	}
	s, err := compiled()
	if err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var value any
	if err := d.Decode(&value); err != nil {
		return err
	}
	if err := s.Validate(value); err != nil {
		return err
	}
	types, err := m.Strings("@type")
	if err != nil || !slices.Contains(types, ModelType) {
		return errors.New("tm: missing tm:ThingModel type")
	}
	return nil
}

// Instance provides missing instance metadata and Forms. Optional affordances
// are included only when their JSON Pointer is in IncludeOptional or Forms
// supplies an entry for them. The template is never mutated. Model constraints
// cannot be overwritten by instance metadata or forms.
type Instance struct {
	Metadata        td.Object
	Forms           map[td.Kind]map[string][]td.Object
	IncludeOptional []string
	Placeholders    map[string]any
}

var placeholder = regexp.MustCompile(`\{\{([^{}]+)\}\}`)

// Instantiate derives a TD from a self-contained TM. It supports placeholders
// in JSON values and optional affordances. tm:extends and tm:ref must be
// resolved separately; this method deliberately rejects unresolved imports.
func (m Model) Instantiate(instance Instance) (*td.Description, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(m.Object)
	if err != nil {
		return nil, err
	}
	resolved, err := substitute(raw, instance.Placeholders, 0)
	if err != nil {
		return nil, err
	}
	o, err := td.DecodeObject(resolved)
	if err != nil {
		return nil, err
	}
	if _, ok := o["links"]; ok {
		var links []td.Object
		if err := o.Get("links", &links); err != nil {
			return nil, err
		}
		for _, link := range links {
			var rel string
			if err := link.Get("rel", &rel); err == nil && (rel == "tm:extends" || rel == "extends") {
				return nil, errors.New("tm: unresolved model inheritance")
			}
		}
	}
	types, err := o.Strings("@type")
	if err != nil {
		return nil, err
	}
	types = slices.DeleteFunc(types, func(s string) bool { return s == ModelType })
	delete(o, "@type")
	if len(types) != 0 {
		if err := o.Set("@type", types); err != nil {
			return nil, err
		}
	}
	optional := make(map[string]bool)
	if _, ok := o["tm:optional"]; ok {
		var pointers []string
		if err := o.Get("tm:optional", &pointers); err != nil {
			return nil, err
		}
		for _, pointer := range pointers {
			optional[pointer] = true
		}
		delete(o, "tm:optional")
	}
	include := make(map[string]bool)
	for _, pointer := range instance.IncludeOptional {
		if !optional[pointer] {
			return nil, fmt.Errorf("tm: unknown optional affordance %q", pointer)
		}
		include[pointer] = true
	}
	for key, value := range instance.Metadata {
		switch key {
		case "id", "title", "base", "security", "securityDefinitions", "forms", "created", "modified":
		default:
			return nil, fmt.Errorf("tm: unsupported instance metadata %q", key)
		}
		if _, exists := o[key]; exists && key != "id" && key != "title" {
			return nil, fmt.Errorf("tm: cannot override model member %q", key)
		}
		o[key] = value
	}
	d := &td.Description{Object: o}
	for kind := range instance.Forms {
		if kind != td.Properties && kind != td.Actions && kind != td.Events {
			return nil, fmt.Errorf("tm: unknown affordance kind %q", kind)
		}
	}
	seen := make(map[string]bool)
	for _, kind := range []td.Kind{td.Properties, td.Actions, td.Events} {
		a, err := d.Affordances(kind)
		if err != nil {
			return nil, err
		}
		for name := range instance.Forms[kind] {
			if _, ok := a[name]; !ok {
				return nil, fmt.Errorf("tm: unknown %s %q", kind, name)
			}
		}
		for name, obj := range a {
			pointer := "/" + string(kind) + "/" + escapePointer(name)
			seen[pointer] = true
			forms, provided := instance.Forms[kind][name]
			if optional[pointer] && !include[pointer] && !provided {
				delete(a, name)
				continue
			}
			if provided {
				if _, exists := obj["forms"]; exists {
					return nil, fmt.Errorf("tm: cannot override model forms for %s", pointer)
				}
				if err := obj.Set("forms", forms); err != nil {
					return nil, err
				}
			}
		}
		if len(a) == 0 {
			delete(o, string(kind))
		} else if err := o.Set(string(kind), a); err != nil {
			return nil, err
		}
	}
	for pointer := range optional {
		if !seen[pointer] {
			return nil, fmt.Errorf("tm: optional pointer does not identify an affordance: %q", pointer)
		}
	}
	// Copy instance RawMessages too, so no mutable input aliases remain.
	final, err := json.Marshal(d)
	if err != nil {
		return nil, err
	}
	d, err = td.Parse(final)
	if err != nil {
		return nil, err
	}
	if err := d.ValidateStrict(); err != nil {
		return nil, err
	}
	return d, nil
}

func escapePointer(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}

// substitute walks JSON without decoding numbers through float64. Full-value
// placeholders may produce any JSON value; embedded placeholders require
// strings. No implicit network resolution or recursive expansion is performed.
func substitute(raw json.RawMessage, values map[string]any, depth int) (json.RawMessage, error) {
	if depth > 64 {
		return nil, errors.New("tm: template nesting exceeds 64")
	}
	switch {
	case len(raw) != 0 && raw[0] == '{':
		o, err := td.DecodeObject(raw)
		if err != nil {
			return nil, err
		}
		for k, v := range o {
			if k == "tm:ref" {
				return nil, errors.New("tm: unresolved tm:ref")
			}
			if strings.Contains(k, "{{") {
				return nil, errors.New("tm: placeholders in keys are not supported")
			}
			next, err := substitute(v, values, depth+1)
			if err != nil {
				return nil, err
			}
			o[k] = next
		}
		return json.Marshal(o)
	case len(raw) != 0 && raw[0] == '[':
		var list []json.RawMessage
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, err
		}
		for i, v := range list {
			next, err := substitute(v, values, depth+1)
			if err != nil {
				return nil, err
			}
			list[i] = next
		}
		return json.Marshal(list)
	case len(raw) != 0 && raw[0] == '"':
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, err
		}
		match := placeholder.FindStringSubmatch(s)
		if match != nil && match[0] == s {
			value, ok := values[match[1]]
			if !ok {
				return nil, fmt.Errorf("tm: missing placeholder %q", match[1])
			}
			return json.Marshal(value)
		}
		var failure error
		s = placeholder.ReplaceAllStringFunc(s, func(token string) string {
			key := placeholder.FindStringSubmatch(token)[1]
			value, ok := values[key].(string)
			if !ok {
				failure = fmt.Errorf("tm: embedded placeholder %q requires a string", key)
			}
			return value
		})
		if failure != nil {
			return nil, failure
		}
		if strings.Contains(s, "{{") {
			return nil, errors.New("tm: unresolved placeholder")
		}
		return json.Marshal(s)
	default:
		return raw, nil
	}
}
