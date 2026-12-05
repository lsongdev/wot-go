# wot-go

A small, composable Go SDK for the W3C Web of Things (WoT).

Connect existing devices and networks without requiring a shared broker,
smart-home platform, or proprietary device model.

## Status

- Thing Description 1.1: extension-preserving JSON, official REC1.1 schema,
  form defaults, DataSchema and security definition validation.
- HTTP Consumer: JSON property read/write and synchronous action invocation.
- HTTP Exposer: generated TD and JSON property/action routes.
- ThingSet: one HTTP mount for a gateway's dynamically registered Things.
- SSE: live property observation and event subscription on both client and server.
- Discovery: HTTP direct and well-known TD retrieval.
- Directory and panel: in-memory Things API, client, and a web panel for
  explicitly configured sources.
- Thing Model: official schema validation and basic template instantiation.
- Planned: independent interoperability, broader gateway coverage, DNS-SD, advanced directory APIs and model inheritance. See the [roadmap](docs/roadmap.md) for the complete backlog.

The SDK has one third-party Go dependency (jsonschema/v5). Full WoT
conformance and independent interoperability testing are still pending.

## Run the registry panel

```sh
go run ./cmd/wot
```

The embedded panel serves the in-memory Things directory and can operate on
explicitly configured devices. Gateways serve their own Thing Descriptions and
interaction endpoints, for example through ThingSet. See the [registry panel guide](docs/registry-panel.md)
for configuration and a two-device loopback demo.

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

## Expose a Thing

Run the loopback example:

```sh
go run ./examples/exposer
```

From another terminal:

```sh
curl http://127.0.0.1:8080/things/light
curl http://127.0.0.1:8080/things/light/properties/power
curl -X PUT -H 'Content-Type: application/json' -d true http://127.0.0.1:8080/things/light/properties/power
```

Create a TD with explicit security metadata, then call NewExposer,
AddProperty and AddAction with application handlers. Handler returns an
http.Handler snapshot for mounting in an existing HTTP server. The SDK
derives access flags and forms from the registered handlers. The example
uses nosec on loopback only; authenticated Things require an HTTPS
public URL and an application authorization callback.

## Expose a gateway's devices

Create a `NewThingSet("https://gateway.local/things")` and mount it at
`/things/` without stripping the path. Create one Exposer per device, e.g.
`https://gateway.local/things/lamp-1` with a stable absolute TD id, then call
`Register` after adding the handlers. Use `Replace` to change affordances
without changing device identity and `Unregister` to remove a device by TD id.
Existing streams end when a Thing is replaced or removed. Each Thing keeps
its own authorization. See the [gateway integration notes](docs/design.md#gateway-integration)
for directory registration and mappings for Zigbee and Mi Home.

## Observe properties and subscribe to events

Enable observation on a registered readable property using
e.EnableObservation("power"), and call e.PublishProperty("power", value)
when the device confirms a new state. AddEvent registers an event with
an optional data schema; EmitEvent publishes a live notification.

Consumers use:

```go
sub, err := thing.ObserveProperty(ctx, "power")
if err != nil {
    return err
}
defer sub.Close()
for {
    value, err := sub.Next()
    if err != nil {
        return err
    }
    fmt.Println(value)
}
```

SubscribeEvent has the same subscription API. Context cancellation or Close
ends the stream. No reconnect, replay or initial state is guaranteed; read
a property explicitly and resynchronize after disconnect. A custom
HTTPClient timeout also applies to the whole subscription. Use a transport
with a response-header timeout and a context to bound subscription setup.

## Discovery and directory

Use discovery.Direct or discovery.WellKnown to retrieve a TD. A directory
can be started with:

```sh
go run ./examples/directory
```

Register a TD with an absolute id using directory.Client.Put, or an anonymous
TD using Post. List, Get, Patch and Delete are also supported. Registration
does not proxy device traffic: advertise absolute Forms or an explicit base
and configure a Consumer URL policy for the originating gateway. Directory
descriptions must not be trusted automatically as authorization to contact
other hosts.

The example is intentionally loopback-only, without authentication or
persistence. Production applications must supply TLS and access control.
DNS-SD, directory discovery descriptors, expiry, pagination, search and
directory event feeds are not implemented yet.

## Thing Models

The tm package validates models against the pinned REC1.1 schema.
Model.Instantiate accepts instance metadata, Forms, optional affordance
pointers and placeholder values, producing a validated TD. It rejects
unresolved tm:extends and tm:ref rather than silently ignoring them.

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
