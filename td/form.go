package td

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Operation identifies the semantic operation of a Form, independently of
// the underlying protocol.
type Operation string

const ReadProperty Operation = "readproperty"
const WriteProperty Operation = "writeproperty"
const ObserveProperty Operation = "observeproperty"
const UnobserveProperty Operation = "unobserveproperty"
const InvokeAction Operation = "invokeaction"
const QueryAction Operation = "queryaction"
const CancelAction Operation = "cancelaction"
const SubscribeEvent Operation = "subscribeevent"
const UnsubscribeEvent Operation = "unsubscribeevent"
const ReadAllProperties Operation = "readallproperties"
const WriteAllProperties Operation = "writeallproperties"
const ReadMultipleProperties Operation = "readmultipleproperties"
const WriteMultipleProperties Operation = "writemultipleproperties"
const ObserveAllProperties Operation = "observeallproperties"
const UnobserveAllProperties Operation = "unobserveallproperties"
const SubscribeAllEvents Operation = "subscribeallevents"
const UnsubscribeAllEvents Operation = "unsubscribeallevents"
const QueryAllActions Operation = "queryallactions"

// Form preserves the original JSON representation of an interaction form.
type Form struct {
	Object
}

// Forms returns the forms declared on an affordance or Thing.
func (o Object) Forms() ([]Form, error) {
	var raw []Object
	if err := o.Get("forms", &raw); err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("td: forms must not be empty")
	}
	out := make([]Form, len(raw))
	for i, obj := range raw {
		if obj == nil {
			return nil, fmt.Errorf("td: forms[%d] must be an object", i)
		}
		out[i] = Form{Object: obj}
	}
	return out, nil
}

func optionalBool(o Object, name string) (bool, error) {
	if _, ok := o[name]; !ok {
		return false, nil
	}
	var v *bool
	if err := o.Get(name, &v); err != nil {
		return false, err
	}
	if v == nil {
		return false, fmt.Errorf("td: %s must be a boolean", name)
	}
	return *v, nil
}

// Operations returns explicit operations or the TD 1.1 defaults for the
// given affordance. Use an empty kind for forms at Thing level, where op is
// required. The source JSON is not modified.
func (f Form) Operations(kind Kind, affordance Object) ([]Operation, error) {
	var allowed []Operation
	switch kind {
	case Properties:
		allowed = []Operation{ReadProperty, WriteProperty, ObserveProperty, UnobserveProperty}
	case Actions:
		allowed = []Operation{InvokeAction, QueryAction, CancelAction}
	case Events:
		allowed = []Operation{SubscribeEvent, UnsubscribeEvent}
	case "":
		allowed = []Operation{ReadAllProperties, WriteAllProperties, ReadMultipleProperties, WriteMultipleProperties, ObserveAllProperties, UnobserveAllProperties, SubscribeAllEvents, UnsubscribeAllEvents, QueryAllActions}
	default:
		return nil, fmt.Errorf("td: unknown affordance kind %q", kind)
	}
	var readOnly, writeOnly bool
	if kind == Properties {
		var err error
		readOnly, err = optionalBool(affordance, "readOnly")
		if err != nil {
			return nil, err
		}
		writeOnly, err = optionalBool(affordance, "writeOnly")
		if err != nil {
			return nil, err
		}
		if readOnly && writeOnly {
			return nil, fmt.Errorf("td: property cannot be both readOnly and writeOnly")
		}
	}
	if _, ok := f.Object["op"]; !ok {
		switch kind {
		case Properties:
			if readOnly {
				return []Operation{ReadProperty}, nil
			}
			if writeOnly {
				return []Operation{WriteProperty}, nil
			}
			return []Operation{ReadProperty, WriteProperty}, nil
		case Actions:
			return []Operation{InvokeAction}, nil
		case Events:
			return []Operation{SubscribeEvent, UnsubscribeEvent}, nil
		default:
			return nil, fmt.Errorf("td: Thing-level form requires op")
		}
	}
	names, err := f.Strings("op")
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("td: op must not be empty")
	}
	out := make([]Operation, 0, len(names))
	for _, name := range names {
		op := Operation(name)
		valid := false
		for _, candidate := range allowed {
			if op == candidate {
				valid = true
				break
			}
		}
		if !valid {
			return nil, fmt.Errorf("td: invalid operation %q for %q", op, kind)
		}
		if (readOnly && op == WriteProperty) || (writeOnly && op == ReadProperty) {
			return nil, fmt.Errorf("td: operation %q conflicts with property access", op)
		}
		out = append(out, op)
	}
	return out, nil
}

// ContentType returns the declared content type or application/json.
func (f Form) ContentType() (string, error) {
	if _, ok := f.Object["contentType"]; !ok {
		return "application/json", nil
	}
	return requiredString(f.Object, "contentType")
}

// HTTPMethod returns the explicit htv:methodName or a supported default.
// Subscription and asynchronous action methods are deliberately not inferred.
func (f Form) HTTPMethod(op Operation) (string, error) {
	if _, ok := f.Object["htv:methodName"]; ok {
		method, err := requiredString(f.Object, "htv:methodName")
		if err != nil {
			return "", err
		}
		if method == "" {
			return "", fmt.Errorf("td: empty HTTP method")
		}
		return method, nil
	}
	switch op {
	case ReadProperty, ReadAllProperties, ReadMultipleProperties:
		return http.MethodGet, nil
	case WriteProperty, WriteAllProperties, WriteMultipleProperties:
		return http.MethodPut, nil
	case InvokeAction:
		return http.MethodPost, nil
	default:
		return "", fmt.Errorf("td: no supported default HTTP method for %q", op)
	}
}

// ResolveHref resolves a non-template href against the TD base or document
// URL. It does not expand URI variables or authorize a network request.
func (f Form) ResolveHref(base string) (*url.URL, error) {
	href, err := requiredString(f.Object, "href")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(href) == "" || strings.ContainsAny(href, "{}") {
		return nil, fmt.Errorf("td: empty href or unsupported URI template")
	}
	u, err := url.Parse(href)
	if err != nil {
		return nil, fmt.Errorf("td: href: %w", err)
	}
	if u.IsAbs() {
		return u, nil
	}
	b, err := url.Parse(base)
	if err != nil || !b.IsAbs() {
		return nil, fmt.Errorf("td: relative href requires an absolute base")
	}
	return b.ResolveReference(u), nil
}
