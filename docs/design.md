# Design

## Goals

Implement the W3C Web of Things standards as small, composable Go packages.
A gateway such as mihome-go or zigbee-go can expose its devices, while an
independent controller can consume devices from multiple gateways. No broker
or central runtime is mandatory.

## Layers

- td: transport-independent JSON model, serialization and validation.
- Runtime (planned): consumed and exposed Things, property/action/event handlers.
- Bindings (planned): HTTP first, SSE observations and event subscriptions next.
  MQTT and CoAP may be added independently.
- Discovery (planned): direct discovery, directory client, DNS-SD.
- Applications: device mappings, automation, HomeKit and MCP live outside the
  generic SDK.

## Data model

A TD is a JSON-LD document with an open vocabulary. Preserve unknown members
and nested JSON values as json.RawMessage; decode known members only when
needed. This avoids silently discarding protocol extensions, custom semantic
annotations or precision of numbers. This preserves JSON values, not original
whitespace, duplicate member names or key order.

The initial package uses a small map-based model with typed access helpers
rather than mirroring the entire specification in closed Go structs.
Do not infer semantic equivalence from property names.

## Validation

Parse checks JSON syntax and object shape. Validate performs a limited TD 1.1
check: version context, title, explicit security definitions and references,
affordance maps and form href presence. It does not perform complete JSON
Schema, JSON-LD, URI, data schema, operation, security scheme or protocol
validation. TD 1.0 compatibility is deferred; the parser can retain other
documents, but Validate targets 1.1.

Next: pin the official TD 1.1 JSON Schema and run official tests; implement
cross-field checks and document precisely which features are supported.
Do not claim W3C conformance based on local round-trip tests.

## Runtime boundaries

The SDK should select forms based on operation and supported binding. It must
not hard-code a device's route structure, assume every property is writable,
or silently downgrade security. Consumers must support cancellation, timeouts
and explicit credential and endpoint policies. Treat external descriptions as
untrusted input; do not fetch arbitrary contexts or credentials automatically.

Exposers should bind handlers to validated interactions and advertise actual
supported operations. Device state and device-specific behavior remain the
responsibility of the application.

## Verification

Use Go unit tests, official W3C fixtures and independent implementations
(Eclipse node-wot and WoT Test Bench) for interoperability. Cross-implementation
tests are required before claiming binding compatibility.
