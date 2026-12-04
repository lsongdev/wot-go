package td

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

const fixture = `{
  "@context": ["https://www.w3.org/2022/wot/td/v1.1", {"ex":"https://example.org/"}],
  "id": "urn:example:lamp",
  "title": "Lamp",
  "securityDefinitions": {"public":{"scheme":"nosec"}},
  "security": ["public"],
  "ex:root": {"large":9007199254740993},
  "properties": {
    "power": {"type":"boolean","ex:property":true,"forms":[
      {"href":"http://localhost:8080/power","op":["readproperty","writeproperty"],"ex:form":42}
    ]}
  },
  "actions": {"toggle":{"forms":[{"href":"http://localhost:8080/toggle"}]}},
  "events": {"pressed":{"forms":[{"href":"http://localhost:8080/pressed"}]}}
}`

func TestRoundTrip(t *testing.T) {
	d, err := Parse([]byte(fixture))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	wantObj, err := Parse([]byte(fixture))
	if err != nil {
		t.Fatal(err)
	}
	var gotObj Description
	if err := json.Unmarshal(got, &gotObj); err != nil {
		t.Fatal(err)
	}
	// Compact both raw values before comparing: whitespace is not significant.
	for k, want := range wantObj.Object {
		w, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		g, err := json.Marshal(gotObj.Object[k])
		if err != nil {
			t.Fatal(err)
		}
		if string(g) != string(w) {
			t.Errorf("%s: got %s, want %s", k, g, w)
		}
	}
	if len(gotObj.Object) != len(wantObj.Object) {
		t.Fatal("object members changed")
	}
	properties, err := d.Affordances(Properties)
	if err != nil {
		t.Fatal(err)
	}
	var forms []Object
	if err := properties["power"].Get("forms", &forms); err != nil {
		t.Fatal(err)
	}
	ops, err := forms[0].Strings("op")
	if err != nil || !reflect.DeepEqual(ops, []string{"readproperty", "writeproperty"}) {
		t.Fatalf("operations: %v, %v", ops, err)
	}
}

func TestNewAndValidation(t *testing.T) {
	d := New("Lamp")
	if err := d.Validate(); err == nil {
		t.Fatal("security must be explicit")
	}
	if err := d.Set("securityDefinitions", map[string]any{"public": map[string]string{"scheme": "nosec"}}); err != nil {
		t.Fatal(err)
	}
	if err := d.Set("security", "public"); err != nil {
		t.Fatal(err)
	}
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := d.Set("security", "unknown"); err != nil {
		t.Fatal(err)
	}
	if err := d.Validate(); err == nil {
		t.Fatal("undefined security reference accepted")
	}
}

func TestMalformedTD(t *testing.T) {
	for _, raw := range []string{"null", "[]", "true", "{} {}"} {
		if _, err := Parse([]byte(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	for _, change := range []struct {
		key string
		raw string
	}{
		{"@context", `["https://www.w3.org/2022/wot/td/v1.1",null]`},
		{"title", "null"},
		{"security", `[null]`},
		{"properties", `{"power":{"forms":[]}}`},
		{"actions", `{"toggle":{"forms":[{"href":null}]}}`},
		{"events", `{"pressed":{"forms":[{"href":"/events","security":"unknown"}]}}`},
	} {
		d, err := Parse([]byte(fixture))
		if err != nil {
			t.Fatal(err)
		}
		d.Object[change.key] = json.RawMessage(change.raw)
		if err := d.Validate(); err == nil {
			t.Errorf("accepted %s: %s", change.key, change.raw)
		}
	}
}

func TestObject(t *testing.T) {
	o := make(Object)
	var s string
	if err := o.Get("x", &s); !errors.Is(err, ErrMissingField) {
		t.Fatalf("missing field: %v", err)
	}
	if err := o.Set("x", "value"); err != nil {
		t.Fatal(err)
	}
	if err := o.Set("x", make(chan int)); err == nil {
		t.Fatal("unsupported value accepted")
	}
	if err := o.Get("x", &s); err != nil || s != "value" {
		t.Fatalf("value changed: %q, %v", s, err)
	}
}
