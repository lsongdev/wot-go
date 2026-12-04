# wot-go

A small, transport-independent Go library for the W3C Web of Things (WoT).

The goal is to make existing devices and networks interoperable without requiring a shared broker, smart-home platform, or proprietary device model.

## Status

Initial implementation: Thing Description 1.1 JSON encoding and decoding, extension-preserving objects, affordance inspection and limited structural validation. Form operation defaults, HTTP method and content type helpers, and relative href resolution. Official W3C REC1.1 JSON Schema validation, DataSchema definition and value validation, and SecurityScheme definition validation. One Go dependency (jsonschema/v5).

HTTP and SSE bindings, runtime interaction, discovery, Thing Models are not implemented yet. Full WoT conformance and interoperability testing are still pending.

## Usage

```go
d := td.New("Example light")
_ = d.Set("securityDefinitions", map[string]any{
    "public": map[string]string{"scheme": "nosec"},
})
_ = d.Set("security", "public")
```

Import `github.com/lsongdev/wot-go/td`. Handle errors from Set in real code. The nosec scheme is suitable only when explicitly intended, for example an offline description or trusted local development setup.

```sh
go run ./examples/td
go test ./...
go vet ./...
go test -race -cover ./...
go test ./td -run='^
```

See [design notes](docs/design.md) for scope and architecture.

## Standards

- [WoT Thing Description 1.1](https://www.w3.org/TR/wot-thing-description11/)
- [WoT Architecture 1.1](https://www.w3.org/TR/wot-architecture11/)
- [WoT Discovery](https://www.w3.org/TR/wot-discovery/)
- [Official TD 1.1 JSON Schema](https://www.w3.org/2022/wot/td-schema/v1.1)
 -fuzz=FuzzParse -fuzztime=15s
```

See [design notes](docs/design.md) for scope and architecture.

## Standards

- [WoT Thing Description 1.1](https://www.w3.org/TR/wot-thing-description11/)
- [WoT Architecture 1.1](https://www.w3.org/TR/wot-architecture11/)
- [WoT Discovery](https://www.w3.org/TR/wot-discovery/)
- [Official TD 1.1 JSON Schema](https://www.w3.org/2022/wot/td-schema/v1.1)

## Validation

`Validate()` checks selected structural and semantic rules. `ValidateSchema()` uses the embedded official W3C REC1.1 JSON Schema; `ValidateStrict()` combines both. `DataSchema.ValidateValue()` checks standard structural value constraints without interpreting arbitrary extension keywords. The schema is pinned, and validation never downloads external schemas or JSON-LD contexts. See [schema provenance and license](td/schemas/NOTICE.md).
