package td

import (
	"encoding/json"
	"fmt"
)

// Description represents a Thing Description, preserving extension terms at
// every level. It is not a Thing Model or a runtime device.
type Description struct {
	Object
}

// New creates the context and title of a TD 1.1 document. Callers must
// explicitly configure security and add the interactions they expose.
func New(title string) *Description {
	d := &Description{Object: make(Object)}
	_ = d.Set("@context", Context11)
	_ = d.Set("title", title)
	return d
}

// Parse decodes a TD without performing semantic validation.
func Parse(data []byte) (*Description, error) {
	o, err := DecodeObject(data)
	if err != nil {
		return nil, err
	}
	return &Description{Object: o}, nil
}

func (d Description) MarshalJSON() ([]byte, error) {
	return json.Marshal(d.Object)
}

func (d *Description) UnmarshalJSON(data []byte) error {
	o, err := DecodeObject(data)
	if err != nil {
		return err
	}
	d.Object = o
	return nil
}

type Kind string

const (
	Properties Kind = "properties"
	Actions    Kind = "actions"
	Events     Kind = "events"
)

// Affordances decodes a named map of interaction affordances. A missing map
// is returned as nil. Editing the returned map does not update the TD until
// the caller stores it again using Set.
func (d Description) Affordances(kind Kind) (map[string]Object, error) {
	switch kind {
	case Properties, Actions, Events:
	default:
		return nil, fmt.Errorf("td: unknown affordance kind %q", kind)
	}
	if _, ok := d.Object[string(kind)]; !ok {
		return nil, nil
	}
	var out map[string]Object
	if err := d.Get(string(kind), &out); err != nil {
		return nil, err
	}
	if out == nil {
		return nil, fmt.Errorf("td: %s must be an object", kind)
	}
	for name, obj := range out {
		if obj == nil {
			return nil, fmt.Errorf("td: %s.%s must be an object", kind, name)
		}
	}
	return out, nil
}

// Strings reads a TD field that accepts a string or an array of strings.
// It does not expand defaults or interpret vocabulary terms.
func (o Object) Strings(name string) ([]string, error) {
	raw, ok := o[name]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrMissingField, name)
	}
	var one *string
	if err := json.Unmarshal(raw, &one); err == nil && one != nil {
		return []string{*one}, nil
	}
	var items []*string
	if err := json.Unmarshal(raw, &items); err != nil || items == nil {
		return nil, fmt.Errorf("td: %s must be a string or array of strings", name)
	}
	out := make([]string, len(items))
	for i, item := range items {
		if item == nil {
			return nil, fmt.Errorf("td: %s[%d] must be a string", name, i)
		}
		out[i] = *item
	}
	return out, nil
}
