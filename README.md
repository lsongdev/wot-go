# wot-go

A small, composable Go SDK for the W3C Web of Things (WoT).

Connect existing devices and networks without requiring a shared broker,
smart-home platform, or proprietary device model.

## Status

- Thing Description 1.1: extension-preserving JSON, official REC1.1 schema,
  form defaults, DataSchema and security definition validation.
- HTTP Consumer: JSON property read/write and synchronous action invocation.
- Planned: HTTP Exposer, SSE, discovery, Thing Models and additional bindings.

The SDK has one third-party Go dependency (jsonschema/v5). Full WoT
conformance and independent interoperability testing are still pending.

## Consume a Thing

```go
import "github.com/lsongdev/wot-go"

thing, err := wot.Consume(ctx, "https://gateway.local/things/lamp")
if err != nil {
    return err
}
value, err := thing.ReadProperty(ctx, "power")
if err != nil {
    return err
}
fmt.Println(value)
return thing.WriteProperty(ctx, "power", true)
```

The consumer follows TD forms instead of hard-coding device endpoints. It
supports JSON, explicit nosec, and HTTPS basic/bearer with an application
authorizer. Use Client.ConsumeDescription for an already fetched TD. See
[design notes](docs/design.md) for network policy and current limitations.

## Validation

Import github.com/lsongdev/wot-go/td. Validate checks selected semantic
rules; ValidateSchema uses the embedded official W3C REC1.1 JSON Schema;
ValidateStrict combines both. DataSchema.ValidateValue checks standard
structural constraints. Validation never downloads external schemas or
JSON-LD contexts. See [schema provenance and license](td/schemas/NOTICE.md).

## Development

```sh
go run ./examples/td
go test ./...
go vet ./...
go test -race -cover ./...
go test ./td -run='^$' -fuzz=FuzzParse -fuzztime=15s
```

## Standards

- [WoT Thing Description 1.1](https://www.w3.org/TR/wot-thing-description11/)
- [WoT Architecture 1.1](https://www.w3.org/TR/wot-architecture11/)
- [WoT Discovery](https://www.w3.org/TR/wot-discovery/)
- [Official TD 1.1 JSON Schema](https://www.w3.org/2022/wot/td-schema/v1.1)
