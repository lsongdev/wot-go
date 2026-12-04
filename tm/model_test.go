package tm

import (
	"encoding/json"
	"testing"

	"github.com/lsongdev/wot-go/td"
)

const lamp = `{
  "@context":["https://www.w3.org/2022/wot/td/v1.1"],
  "@type":"tm:ThingModel",
  "title":"Light",
  "id":"urn:example:{{id}}",
  "tm:optional":["/events/pressed"],
  "properties":{"level":{"type":"integer","minimum":0,"maximum":"{{max}}"}},
  "events":{"pressed":{"data":{"type":"string"}}}
}`

func obj(t *testing.T, raw string) td.Object {
	t.Helper()
	o, err := td.DecodeObject([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestInstantiate(t *testing.T) {
	m, err := Parse([]byte(lamp))
	if err != nil {
		t.Fatal(err)
	}
	i := Instance{
		Metadata: obj(t, `{"security":"local","securityDefinitions":{"local":{"scheme":"nosec"}}}`),
		Forms: map[td.Kind]map[string][]td.Object{
			td.Properties: {"level": {obj(t, `{"href":"http://localhost/level"}`)}},
		},
		Placeholders: map[string]any{"id": "lamp1", "max": 100},
	}
	d, err := m.Instantiate(i)
	if err != nil {
		t.Fatal(err)
	}
	var id string
	if err := d.Get("id", &id); err != nil || id != "urn:example:lamp1" {
		t.Fatalf("id: %q, %v", id, err)
	}
	if _, ok := d.Object["@type"]; ok {
		t.Fatal("model type retained")
	}
	if _, ok := d.Object["events"]; ok {
		t.Fatal("optional event was not omitted")
	}
	properties, err := d.Affordances(td.Properties)
	if err != nil {
		t.Fatal(err)
	}
	if err := (td.DataSchema{Object: properties["level"]}).ValidateValue(101); err == nil {
		t.Fatal("model limit lost")
	}
	i.Forms[td.Events] = map[string][]td.Object{"pressed": {obj(t, `{"href":"http://localhost/events","subprotocol":"sse"}`)}}
	d, err = m.Instantiate(i)
	if err != nil {
		t.Fatal(err)
	}
	events, err := d.Affordances(td.Events)
	if err != nil || events["pressed"] == nil {
		t.Fatalf("optional event absent: %v", err)
	}
	if _, err := m.Instantiate(Instance{Metadata: i.Metadata}); err == nil {
		t.Fatal("unresolved template accepted")
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(raw); err != nil {
		t.Fatal(err)
	}
}

func TestRejectUnresolvedReference(t *testing.T) {
	for _, raw := range []string{
		`{"@context":["https://www.w3.org/2022/wot/td/v1.1"],"@type":"tm:ThingModel","properties":{"a":{"tm:ref":"#/properties/b"},"b":{"type":"boolean"}}}`,
		`{"@context":["https://www.w3.org/2022/wot/td/v1.1"],"@type":"tm:ThingModel","links":[{"rel":"tm:extends","href":"https://example.org/model"}]}`,
	} {
		m, err := Parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Instantiate(Instance{}); err == nil {
			t.Fatal("unresolved reference accepted")
		}
	}
}
