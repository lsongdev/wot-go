// Package td provides JSON representations of W3C WoT Thing Descriptions.
package td

import (
	"encoding/json"
	"errors"
	"fmt"
)

const (
	Context11 = "https://www.w3.org/2022/wot/td/v1.1"
	Context10 = "https://www.w3.org/2019/wot/td/v1"
	MediaType = "application/td+json"
)

// ErrMissingField indicates that an optional or required member is absent.
var ErrMissingField = errors.New("td: missing field")

// Object stores JSON members without losing unknown vocabulary or JSON-LD
// extensions. Nested members remain raw until explicitly decoded.
type Object map[string]json.RawMessage

// Get decodes a member into dst, which must be a non-nil pointer.
func (o Object) Get(name string, dst any) error {
	raw, ok := o[name]
	if !ok {
		return fmt.Errorf("%w: %s", ErrMissingField, name)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("td: %s: %w", name, err)
	}
	return nil
}

// Set encodes a JSON member. On failure the original member is unchanged.
func (o Object) Set(name string, value any) error {
	if o == nil {
		return errors.New("td: nil object")
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("td: %s: %w", name, err)
	}
	o[name] = raw
	return nil
}

// DecodeObject parses exactly one JSON object. It does not validate TD syntax.
func DecodeObject(data []byte) (Object, error) {
	var o Object
	if err := json.Unmarshal(data, &o); err != nil {
		return nil, fmt.Errorf("td: decode object: %w", err)
	}
	if o == nil {
		return nil, errors.New("td: expected JSON object")
	}
	return o, nil
}
