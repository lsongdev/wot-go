package td

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v5"
)

//go:embed schemas/td-1.1.json
var officialSchema []byte

// Match the unmodified official schema's $id. The bytes are embedded and
// no network request is made, even when resolving references.
const schemaID = "https://raw.githubusercontent.com/w3c/wot-thing-description/main/validation/td-json-schema-validation.json"

type schemas struct {
	description *jsonschema.Schema
	data        *jsonschema.Schema
	security    *jsonschema.Schema
}

func offlineCompiler() *jsonschema.Compiler {
	c := jsonschema.NewCompiler()
	c.Draft = jsonschema.Draft7
	c.LoadURL = func(uri string) (io.ReadCloser, error) {
		return nil, fmt.Errorf("td: external schema loading disabled: %s", uri)
	}
	return c
}

var loadSchemas = sync.OnceValues(func() (schemas, error) {
	c := offlineCompiler()
	if err := c.AddResource(schemaID, bytes.NewReader(officialSchema)); err != nil {
		return schemas{}, err
	}
	var s schemas
	var err error
	if s.description, err = c.Compile(schemaID); err != nil {
		return schemas{}, err
	}
	if s.data, err = c.Compile(schemaID + "#/definitions/dataSchema"); err != nil {
		return schemas{}, err
	}
	if s.security, err = c.Compile(schemaID + "#/definitions/securityScheme"); err != nil {
		return schemas{}, err
	}
	return s, nil
})

func decodeValue(data []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var value any
	if err := d.Decode(&value); err != nil {
		return nil, err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("td: expected exactly one JSON value")
	}
	return value, nil
}

func validateObject(s *jsonschema.Schema, o Object) error {
	raw, err := json.Marshal(o)
	if err != nil {
		return err
	}
	value, err := decodeValue(raw)
	if err != nil {
		return err
	}
	return s.Validate(value)
}

// ValidateSchema validates the document against the pinned W3C REC1.1
// JSON Schema. This is structural validation, not full WoT conformance.
func (d Description) ValidateSchema() error {
	s, err := loadSchemas()
	if err != nil {
		return fmt.Errorf("td: load official schema: %w", err)
	}
	return validateObject(s.description, d.Object)
}

// ValidateStrict combines official schema validation with the package's
// additional semantic checks. It is not a full conformance test.
func (d Description) ValidateStrict() error {
	if err := d.ValidateSchema(); err != nil {
		return err
	}
	return d.Validate()
}

// ValidateDataSchema checks a DataSchema definition (not a device value).
func ValidateDataSchema(o Object) error {
	s, err := loadSchemas()
	if err != nil {
		return err
	}
	return validateObject(s.data, o)
}

// ValidateSecurityScheme checks a SecurityScheme definition. Cross-references
// to other security definitions are checked at the Thing level.
func ValidateSecurityScheme(o Object) error {
	s, err := loadSchemas()
	if err != nil {
		return err
	}
	return validateObject(s.security, o)
}
