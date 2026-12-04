package td

import (
	"encoding/json"
	"testing"
)

func TestOfficialSchema(t *testing.T) {
	d, err := Parse([]byte(fixture))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.ValidateStrict(); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		key, value string
	}{
		{"title", "42"},
		{"securityDefinitions", `{"public":{"scheme":"invalid"}}`},
		{"properties", `{"power":{"type":"wrong","forms":[{"href":"https://example.org/power"}]}}`},
		{"actions", `{"speak":{"input":{"type":"number","minimum":"bad"},"forms":[{"href":"/speak"}]}}`},
		{"events", `{"pressed":{"data":{"type":"wrong"},"forms":[{"href":"/pressed"}]}}`},
	} {
		d, err := Parse([]byte(fixture))
		if err != nil {
			t.Fatal(err)
		}
		d.Object[tt.key] = json.RawMessage(tt.value)
		if err := d.ValidateSchema(); err == nil {
			t.Errorf("accepted %s: %s", tt.key, tt.value)
		}
	}
}

func TestStrictSecurityReferences(t *testing.T) {
	d, err := Parse([]byte(fixture))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Set("security", "missing"); err != nil {
		t.Fatal(err)
	}
	if err := d.ValidateStrict(); err == nil {
		t.Fatal("accepted undefined security")
	}
}

func TestSecuritySchemeSchema(t *testing.T) {
	for _, tt := range []struct {
		raw   string
		valid bool
	}{
		{`{"scheme":"nosec"}`, true},
		{`{"scheme":"basic","in":"header"}`, true},
		{`{"scheme":"combo","oneOf":["basic","token"]}`, true},
		{`{"scheme":"vendor:custom"}`, true},
		{`{"scheme":"unknown"}`, false},
		{`{"scheme":"combo","oneOf":["basic"]}`, false},
		{`{"scheme":null}`, false},
	} {
		err := ValidateSecurityScheme(object(t, tt.raw))
		if (err == nil) != tt.valid {
			t.Errorf("%s: valid=%v, error=%v", tt.raw, tt.valid, err)
		}
	}
}

func TestDataSchemaValues(t *testing.T) {
	for _, tt := range []struct {
		name, schema, value string
		valid               bool
	}{
		{"boolean", `{"type":"boolean"}`, "true", true},
		{"wrong type", `{"type":"boolean"}`, "1", false},
		{"integer", `{"type":"integer","minimum":0,"maximum":100}`, "80", true},
		{"range", `{"type":"integer","minimum":0,"maximum":100}`, "101", false},
		{"fraction", `{"type":"integer"}`, "1.5", false},
		{"precision", `{"type":"integer","const":9007199254740993}`, "9007199254740992", false},
		{"multiple", `{"type":"number","multipleOf":0.1}`, "0.3", true},
		{"enum", `{"enum":["single","double"]}`, `"hold"`, false},
		{"length", `{"type":"string","minLength":2}`, `"x"`, false},
		{"array", `{"type":"array","items":{"type":"number"},"minItems":1}`, "[1,2]", true},
		{"array item", `{"type":"array","items":{"type":"number"}}`, `[1,"x"]`, false},
		{"object", `{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}`, `{"text":"hello"}`, true},
		{"required", `{"type":"object","required":["text"]}`, "{}", false},
		{"nested", `{"type":"object","properties":{"a":{"type":"array","items":{"type":"boolean"}}}}`, `{"a":[1]}`, false},
		{"one of", `{"oneOf":[{"type":"string"},{"type":"boolean"}]}`, "false", true},
		{"one of overlapping", `{"oneOf":[{"type":"number"},{"type":"integer"}]}`, "1", false},
		{"extension ignored", `{"type":"integer","$ref":"https://example.org/untrusted"}`, "1", true},
		{"null", `{"type":"null"}`, "null", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := DataSchema{Object: object(t, tt.schema)}
			if err := s.Validate(); err != nil {
				t.Fatal(err)
			}
			err := s.ValidateValue(json.RawMessage(tt.value))
			if (err == nil) != tt.valid {
				t.Fatalf("valid=%v, error=%v", tt.valid, err)
			}
		})
	}
}

func TestInvalidDataSchema(t *testing.T) {
	for _, raw := range []string{
		`{"type":"wrong"}`,
		`{"minimum":"zero"}`,
		`{"properties":{"nested":{"type":"wrong"}}}`,
		`{"type":"array","minItems":-1}`,
	} {
		if err := ValidateDataSchema(object(t, raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}
