package td

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Validate checks a deliberately limited set of TD 1.1 structural and
// cross-reference requirements. It is not a full W3C conformance validator.
func (d Description) Validate() error {
	if !hasContext(d.Object["@context"]) {
		return errors.New("td: missing TD 1.1 context")
	}
	if _, err := requiredString(d.Object, "title"); err != nil {
		return err
	}
	var schemes map[string]Object
	if err := d.Get("securityDefinitions", &schemes); err != nil {
		return err
	}
	if len(schemes) == 0 {
		return errors.New("td: securityDefinitions must not be empty")
	}
	for name, scheme := range schemes {
		if value, err := requiredString(scheme, "scheme"); err != nil || value == "" {
			return fmt.Errorf("td: invalid security scheme %q", name)
		}
	}
	if err := validateSecurity(d.Object, schemes, true); err != nil {
		return err
	}
	if err := validateForms(d.Object, schemes, false, ""); err != nil {
		return fmt.Errorf("td: thing: %w", err)
	}
	for _, kind := range []Kind{Properties, Actions, Events} {
		affordances, err := d.Affordances(kind)
		if err != nil {
			return err
		}
		for name, a := range affordances {
			if err := validateForms(a, schemes, true, kind); err != nil {
				return fmt.Errorf("td: %s.%s: %w", kind, name, err)
			}
		}
	}
	return nil
}

func requiredString(o Object, name string) (string, error) {
	var value *string
	if err := o.Get(name, &value); err != nil {
		return "", err
	}
	if value == nil {
		return "", fmt.Errorf("td: %s must be a string", name)
	}
	return *value, nil
}

func hasContext(raw json.RawMessage) bool {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return one == Context11
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return false
	}
	found := false
	for _, item := range items {
		var uri *string
		if json.Unmarshal(item, &uri) == nil && uri != nil {
			found = found || *uri == Context11
			continue
		}
		if _, err := DecodeObject(item); err != nil {
			return false
		}
	}
	return found
}

func validateSecurity(o Object, schemes map[string]Object, required bool) error {
	if _, ok := o["security"]; !ok && !required {
		return nil
	}
	names, err := o.Strings("security")
	if err != nil {
		return err
	}
	if len(names) == 0 {
		return errors.New("td: security must not be empty")
	}
	for _, name := range names {
		if _, ok := schemes[name]; !ok {
			return fmt.Errorf("td: undefined security scheme %q", name)
		}
	}
	return nil
}

func validateForms(o Object, schemes map[string]Object, required bool, kind Kind) error {
	if _, ok := o["forms"]; !ok && !required {
		return nil
	}
	var forms []Object
	if err := o.Get("forms", &forms); err != nil {
		return err
	}
	if len(forms) == 0 {
		return errors.New("td: forms must not be empty")
	}
	for i, form := range forms {
		href, err := requiredString(form, "href")
		if err != nil || strings.TrimSpace(href) == "" {
			return fmt.Errorf("td: forms[%d] requires a nonempty href", i)
		}
		f := Form{Object: form}
		if _, err := f.Operations(kind, o); err != nil {
			return fmt.Errorf("td: forms[%d]: %w", i, err)
		}
		if _, err := f.ContentType(); err != nil {
			return fmt.Errorf("td: forms[%d]: %w", i, err)
		}
		if err := validateSecurity(form, schemes, false); err != nil {
			return fmt.Errorf("td: forms[%d]: %w", i, err)
		}
	}
	return nil
}
