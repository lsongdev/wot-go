package td

import (
	"encoding/json"
	"reflect"
	"testing"
)

func object(t *testing.T, data string) Object {
	t.Helper()
	o, err := DecodeObject([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestFormOperations(t *testing.T) {
	tests := []struct {
		name       string
		kind       Kind
		affordance string
		form       string
		want       []Operation
		fail       bool
	}{
		{"default property", Properties, "{}", "{}", []Operation{ReadProperty, WriteProperty}, false},
		{"read only", Properties, `{"readOnly":true}`, "{}", []Operation{ReadProperty}, false},
		{"write only", Properties, `{"writeOnly":true}`, "{}", []Operation{WriteProperty}, false},
		{"action default", Actions, "{}", "{}", []Operation{InvokeAction}, false},
		{"event default", Events, "{}", "{}", []Operation{SubscribeEvent, UnsubscribeEvent}, false},
		{"explicit single", Properties, "{}", `{"op":"observeproperty"}`, []Operation{ObserveProperty}, false},
		{"explicit list", Actions, "{}", `{"op":["invokeaction","queryaction"]}`, []Operation{InvokeAction, QueryAction}, false},
		{"thing level", "", "{}", `{"op":"readallproperties"}`, []Operation{ReadAllProperties}, false},
		{"missing thing op", "", "{}", "{}", nil, true},
		{"invalid kind", Kind("other"), "{}", "{}", nil, true},
		{"invalid op", Events, "{}", `{"op":"readproperty"}`, nil, true},
		{"empty op", Properties, "{}", `{"op":[]}`, nil, true},
		{"null op", Properties, "{}", `{"op":null}`, nil, true},
		{"null access", Properties, `{"readOnly":null}`, "{}", nil, true},
		{"conflicting access", Properties, `{"readOnly":true,"writeOnly":true}`, "{}", nil, true},
		{"write forbidden", Properties, `{"readOnly":true}`, `{"op":"writeproperty"}`, nil, true},
		{"read forbidden", Properties, `{"writeOnly":true}`, `{"op":"readproperty"}`, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := Form{Object: object(t, tt.form)}
			got, err := f.Operations(tt.kind, object(t, tt.affordance))
			if (err != nil) != tt.fail || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %v, %v; want %v, fail=%v", got, err, tt.want, tt.fail)
			}
			if _, ok := f.Object["op"]; tt.form == "{}" && ok {
				t.Fatal("default resolution mutated form")
			}
		})
	}
}

func TestFormHTTPDefaults(t *testing.T) {
	f := Form{Object: object(t, "{}")}
	for op, want := range map[Operation]string{ReadProperty: "GET", WriteProperty: "PUT", InvokeAction: "POST"} {
		got, err := f.HTTPMethod(op)
		if err != nil || got != want {
			t.Fatalf("%s: got %q, %v", op, got, err)
		}
	}
	if _, err := f.HTTPMethod(SubscribeEvent); err == nil {
		t.Fatal("inferred unsupported method")
	}
	if got, err := f.ContentType(); err != nil || got != "application/json" {
		t.Fatalf("default content type: %q, %v", got, err)
	}
	f = Form{Object: object(t, `{"htv:methodName":"PATCH","contentType":"text/plain"}`)}
	if got, err := f.HTTPMethod(WriteProperty); err != nil || got != "PATCH" {
		t.Fatalf("explicit method: %q, %v", got, err)
	}
	if got, err := f.ContentType(); err != nil || got != "text/plain" {
		t.Fatalf("explicit content type: %q, %v", got, err)
	}
}

func TestResolveHref(t *testing.T) {
	for _, tt := range []struct {
		href, base, want string
	}{
		{"power", "https://example.org/things/lamp/", "https://example.org/things/lamp/power"},
		{"/power", "https://example.org/things/lamp/", "https://example.org/power"},
		{"https://example.org/power", "", "https://example.org/power"},
		{"mqtt://broker.local/topic", "", "mqtt://broker.local/topic"},
		{"power", "", ""},
		{"power", "relative", ""},
		{"power/{id}", "https://example.org/", ""},
		{"https://%zz", "", ""},
		{"", "https://example.org/", ""},
	} {
		f := Form{Object: make(Object)}
		if err := f.Set("href", tt.href); err != nil {
			t.Fatal(err)
		}
		got, err := f.ResolveHref(tt.base)
		if tt.want == "" {
			if err == nil {
				t.Errorf("accepted %q with base %q", tt.href, tt.base)
			}
		} else if err != nil || got.String() != tt.want {
			t.Errorf("%q: got %v, %v; want %q", tt.href, got, err, tt.want)
		}
	}
}

func TestValidateOperations(t *testing.T) {
	for _, value := range []string{
		`{"power":{"forms":[{"href":"/power","op":"invokeaction"}]}}`,
		`{"power":{"readOnly":true,"forms":[{"href":"/power","op":"writeproperty"}]}}`,
		`{"power":{"forms":[{"href":"/power","contentType":null}]}}`,
	} {
		d, err := Parse([]byte(fixture))
		if err != nil {
			t.Fatal(err)
		}
		d.Object["properties"] = json.RawMessage(value)
		if err := d.Validate(); err == nil {
			t.Errorf("accepted %s", value)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(fixture))
	f.Add([]byte("{}"))
	f.Add([]byte("null"))
	f.Add([]byte(`{"properties":{"x":null}}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := Parse(data)
		if err != nil {
			return
		}
		_ = d.Validate()
		encoded, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Parse(encoded); err != nil {
			t.Fatal(err)
		}
	})
}
