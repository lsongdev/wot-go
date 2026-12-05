# Design

## Goals

Implement the W3C Web of Things standards as small, composable Go packages.
A gateway such as mihome-go or zigbee-go can expose its devices, while an
independent controller can consume devices from multiple gateways. No broker
or central runtime is mandatory.

## Layers

- td: transport-independent JSON model, serialization and validation.
- Runtime: consumed and exposed Things, property/action/event handlers.
- Bindings: HTTP JSON and live SSE subset implemented; MQTT and CoAP may be
  added independently.
- Discovery: HTTP direct and well-known retrieval and directory client/server;
  DNS-SD remains planned.
- tm: Thing Model schema validation and basic instantiation.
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
affordance maps, form href presence, operations by affordance kind and property access, and contentType shape. It does not perform complete JSON
Schema, JSON-LD, URI, data schema, complete operation, security scheme or protocol
validation. TD 1.0 compatibility is deferred; the parser can retain other
documents, but Validate targets 1.1.

The official REC1.1 schema is now embedded; next, run official test fixtures and implement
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

## Form helpers

Resolve default operations according to TD 1.1 without mutating documents. HTTP method and content type helpers are used by the runtime. ResolveHref accepts an explicit base URL and rejects URI templates until template expansion is implemented. The helpers do not execute requests or enforce network policy.

CI tests the minimum Go version and current stable, runs race detection and coverage, and fuzzes TD parsing and round-trip encoding. Official W3C schema validation is now available; official fixture coverage and interoperability tests are still pending.

## Official schema and value validation

Pin the unmodified REC1.1 schema and compile it once. ValidateSchema validates the full document against that schema; ValidateStrict adds existing semantic checks. Neither asserts complete conformance. DataSchema.ValidateValue projects only standardized structural keywords into an isolated Draft 7 schema; arbitrary extensions, remote refs, format and content metadata are not evaluated. Input numbers use json.Number. Security scheme definition validation is separate from authentication and authorization. The only dependency is jsonschema/v5, pinned in go.mod and go.sum. See td/schemas/NOTICE.md for provenance.

## HTTP Consumer

The root wot package contains the first concrete runtime: Client.Consume fetches a TD or Client.ConsumeDescription accepts a previously obtained one. Thing holds a private immutable description snapshot. Form selection considers operation, URL scheme, media type, subprotocol, and supported security. The initial binding handles JSON property reads/writes and synchronous action invocation; inputs and outputs are checked against DataSchema. HTTP errors are returned without response bodies. Accepted (202) actions are not treated as completed. There is no automatic retry of another form after sending a request.

Default requests have a 15-second timeout and 4 MiB response limit; redirects are disabled, and form URLs are same-origin with the original TD by default. AllowURL explicitly opts into application-defined endpoint policy, including cross-origin forms. This is not a complete SSRF defense: applications accepting untrusted URLs must enforce address/DNS/dial restrictions using a suitable transport. HTTPS basic/bearer header credentials are supplied by an application callback; no credentials are derived from TD fields. Multiple/combined security schemes, URI variables, non-JSON encodings, asynchronous actions and MQTT are not supported yet. SSE is described below. A successful property write does not prove a physical device reached the target state.

HTTP integration tests use httptest, covering form selection, network policy, request/response validation, authentication, cancellation, and immutable snapshots. External interoperability tests are still required.

## HTTP Exposer

NewExposer accepts explicit public URL and TD metadata, including security. AddProperty and AddAction generate forms and derive supported operations from application callbacks. Handler returns a static snapshot suitable for mounting in an existing HTTP server at the public path and its descendants; the server must preserve that path. The device application owns state, locking, hardware operations, TLS termination and authorization. A basic/bearer TD requires a request authorization callback for all routes, including TD retrieval; nosec must be explicit. The SDK does not implement credential storage or authentication policy. The generated JSON subset validates input before invoking handlers, validates output before sending, caps request/response payloads at 4 MiB, and uses 204 for successful writes and actions with no output. Errors do not expose device internals. Route names are restricted to unreserved URI segments. Dynamic registration, URI templates, batch operations and asynchronous actions are deferred. Event and subscription support is described below. The example listens only on loopback. httptest covers consumer/exposer round trips and direct HTTP error cases; independent interoperability remains pending.

## SSE binding

The JSON SSE subset follows TD forms with subprotocol sse and JSON contentType; the HTTP response is text/event-stream. Property observations use a dedicated /observe route advertised in the TD. The Exposer includes the affordance name in the SSE event field. The Consumer accepts named matching events and unnamed dedicated-stream messages, supports CR/LF/CRLF and multi-line data, limits each message to 256 KiB and validates each JSON notification. Close or context cancellation ends the subscription; no hidden goroutine, automatic reconnect or replay. Default stream requests have no overall timeout; applications should configure context and transport response-header timeouts. Custom HTTPClient timeouts apply unchanged.

Registration remains static. EnableObservation and AddEvent must run before serving or publishing. PublishProperty and EmitEvent are concurrent-safe after registration, validate payloads and fan out to bounded per-listener queues (16 messages, 64 active listeners per affordance). Slow listeners are disconnected, not allowed to block publishers; server writes use deadlines when supported by the HTTP writer and heartbeat comments every 15 seconds. The application owns hardware state and explicitly publishes confirmed updates. No initial notification, event history, IDs, replay, batch subscriptions or subscription-input parameters are implemented. The SDK does not claim full HTTP SSE Profile conformance; the profile remains a separate specification and independent interop is pending.

## Discovery, directory and Thing Models

Discovery provides direct and well-known HTTP retrieval using the existing Consumer policy. It does not automatically follow links or discover hosts via DNS-SD. The standalone directory package implements the Things API subset: PUT identified TDs, POST anonymous TDs with UUIDs, GET/HEAD, list, JSON Merge Patch and DELETE. IDs are URI path-escaped. Storage is bounded and in-memory (1024 entries, 1 MiB per TD, 16 MiB total); mutation is synchronized, list ordering deterministic, errors use Problem Details. Authentication and TLS are application responsibilities. Registration metadata, expiry, directory self-description, pagination, search and directory events are deferred. Relative Forms need an explicit device base when stored in a directory; the directory is not a reverse proxy.

The tm package embeds the unmodified official REC1.1 TM schema, validates offline and derives TDs from self-contained models with placeholders, instance security and communication metadata, and optional affordances. It does not overwrite existing model constraints or resolve external references. tm:ref and tm:extends are rejected during instantiation, not ignored. Independent standard fixture and interoperability tests are still pending.

## Gateway integration

A gateway can mount a ThingSet at its public path (e.g. `/things/`) and
register one completed Exposer per device. Register, Replace and Unregister
may run while HTTP requests are being served. Replacement keeps the same
public path and TD id and ends existing streams; a consumer can refetch the
TD and subscribe again. Removing a Thing stops its routes and cancels open
requests. This does not undo a device operation already sent.

ThingSet deliberately does not serve a public list. Gateways that expose
discovery can register the generated TD in an explicitly authorized Thing
Description Directory, using Put on registration or replacement and Delete
on removal. Successful directory registration is not permission to control a
device. Origin policies, TLS and request authorization stay in force.

| Concern | zigbee-go adapter | mihome-go adapter |
| --- | --- | --- |
| Stable TD identity | Use gateway instance + IEEE address, not the changing Zigbee network address. | Use gateway instance + MIoT device ID, not its name or home label. |
| Device capabilities | Map ZCL/exposes by endpoint; preserve separate services when a device has multiple endpoints. | Map the MIoT spec's service and property IDs, types, unit and access flags. |
| State and events | Read the gateway state; publish confirmed device updates, and emit button presses as discrete events. | Read current MIoT state; publish changes from events where enabled, or use bounded polling only for readable properties. |
| Writes | Map to a gateway command and distinguish delivery from confirmed state. | Map to an MIoT write; publish observed or read-back values, not the intended value. |

The initial common fixture uses a boolean `on` property, not device-specific
property IDs. Real adapters must attach agreed semantic annotations or use
an explicit mapping: arbitrary TD keys do not guarantee semantic equivalence.
After a source disconnect, read fresh state before forwarding normal live
updates; do not replay transient button events or present stale values as
confirmed. Cloud-dependent Mi Home events are optional and must not prevent
a Zigbee device working. Start with one light and one plug; no lock, heater,
camera, pairing or admin routes are needed for this first integration.

The integration test drives two simulated sources through the same HTTP
Consumer and Thing Description Directory, and verifies state confirmation,
subscription cancellation and removal. This is not hardware or independent
WoT implementation verification.

## Roadmap

See [roadmap.md](roadmap.md) for the prioritized backlog, remaining specification
coverage, independent interoperability and downstream gateway integration tasks.
