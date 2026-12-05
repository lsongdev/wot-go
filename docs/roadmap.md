# Roadmap

Baseline: 5912dca (TD/TM, HTTP/SSE, discovery and directory integration).
The CI run [47366296225](https://github.com/lsongdev/wot-go/actions/runs/47366296225)
passed on this baseline, including both Go versions, race detection and fuzzing.
This demonstrates local implementation consistency, not full W3C conformance.

## Principles

Keep the SDK small and composable. Preserve the open TD vocabulary and
independent device networks. No mandatory broker, central controller, device
ontology, database, or smart-home framework. Implement stable WoT 1.1 first;
track newer drafts separately. Add dependencies only for demonstrated needs.
Keep device-specific mappings, automation and platform bridges outside the SDK.
Unchecked tasks below are not implemented or independently verified.

## P0: interoperability and real gateway integration

- [ ] Pin an Eclipse node-wot release and its dependencies in a dedicated CI
  job; start independent HTTP test Things with bounded startup/teardown.
- [ ] Test Go Consumer -> node-wot Exposer and node-wot Consumer -> Go Exposer
  for TD retrieval, read/write, synchronous actions, errors and JSON types.
- [ ] Verify property observation and event subscription in both directions
  against an independent implementation supporting the relevant SSE binding;
  document differences in Forms, media types and notification framing.
- [ ] Import pinned official TD/TM positive and negative fixtures with
  provenance; exercise defaults, extensions, schema and semantic validation.
- [ ] Test directory client/server against an independent W3C-compatible
  directory (e.g. TinyIoT after checking its supported specification version).
- [ ] Publish a feature/interop matrix with tested versions and unsupported
  operations; do not claim certification or general conformance.
- [ ] Integrate mihome-go: derive stable Thing IDs from device identity;
  translate MIoT services, properties, actions and events, retaining native
  IDs, access flags, ranges, units, enums and parameter schemas. Map reads,
  writes and action calls to existing device APIs; publish confirmed state and
  device events. Handle offline devices, API failures and spec changes.
- [ ] Integrate zigbee-go: translate exposes and endpoint capabilities to
  TDs; preserve IEEE address/endpoint identity; use gateway command and event
  APIs, distinguish command acceptance from confirmed state, and surface
  availability and device removal.
- [ ] Test a cross-network automation: Zigbee button event -> WoT Consumer ->
  MIoT light write -> independently observed physical state. Test with
  simulated adapters in CI and real devices separately.
- [ ] Validate that both gateways can coexist in one directory and run
  independently when the directory is offline. Keep adapters in their own
  repositories; document version compatibility and setup.

## P1: discovery and directory completeness

### Discovery

- [ ] DNS-SD/mDNS introduction: discover and advertise _wot._tcp and
  directory service subtype as specified; handle interfaces, IPv4/IPv6,
  service removal, duplicates, cancellation and scoped networks.
- [ ] Implement ThingLink and ThingDirectory exploration with explicit URL
  policy, bounded traversal, cycle detection and correct source/base handling.
- [ ] Support serving appropriate discovery documents at /.well-known/wot;
  document authentication and visibility policy.
- [ ] Verify DNS-SD TXT records, paths and discovery behavior against the
  published WoT Discovery specification and independent implementations.

### Thing Description Directory

- [ ] Implement directory self-description and discovery advertisement.
- [ ] Complete registration metadata and expiration/renewal, with deterministic
  clocks and cleanup; handle restart, update and deletion semantics.
- [ ] Introduce a minimal storage interface only when persistence is needed;
  retain the in-memory implementation and add optional persistent storage.
- [ ] Implement standard pagination, query parameters, Link headers and client
  traversal; ensure collections are not silently truncated.
- [ ] Add standard JSONPath search and evaluate XPath/SPARQL requirements;
  bound query cost and document any unsupported query language.
- [ ] Add directory lifecycle notifications/event subscriptions and client
  handling; test concurrent registrations, updates, expiry and disconnects.
- [ ] Audit HTTP status codes, media types, ID escaping, Location, conditional
  requests and error semantics against the published API; verify PUT/POST
  behavior and metadata ownership with interoperability fixtures.
- [ ] Define deployment-level TLS, registration ownership, access control,
  quotas, audit policy and graceful shutdown. No public anonymous writable
  directory by default in production.

## P1: TD, security and model completeness

### Thing Description and DataSchema

- [ ] Complete normative cross-field validation beyond embedded REC1.1
  JSON Schema; verify operation defaults, context ordering and feature flags.
- [ ] Validate URI templates and implement URI variable expansion and typed
  parameter validation (Thing and affordance scope).
- [ ] Review supported DataSchema constraints, including format, content
  encoding/media type, tuple arrays, nesting and numeric precision; distinguish
  annotations from constraints and reject unsupported required semantics.
- [ ] Consider reusable compiled value validators; benchmark and fuzz nested
  schemas, malformed JSON and large input.
- [ ] Clarify TD 1.0 compatibility policy and JSON-LD extension handling;
  do not automatically dereference remote contexts.

### Security

- [ ] Validate combo security oneOf/allOf references, missing names and cycles.
- [ ] Define supported authentication combinations and form overrides; avoid
  silently weakening security when selecting a form.
- [ ] Evaluate API key, OAuth2, digest, PSK, auto and vendor schemes according
  to binding support and real use cases. Keep credential provisioning and
  authorization policy with the application.
- [ ] Audit endpoint policies, DNS/transport restrictions, redirect handling,
  credential scope, proxy behavior and untrusted descriptions. Test SSRF
  boundaries including DNS rebinding in application-configured transports.

### Thing Model

- [ ] Implement tm:extends and tm:ref with explicit resolver/loader, bounded
  graph traversal, cycle detection, conflict checks and deterministic merging.
- [ ] Verify placeholder substitution, optional affordance selection, JSON
  Pointer escaping, context/type merging and version semantics against
  official examples; reject unresolved references and ambiguous templates.
- [ ] Preserve model constraints during instantiation and validate the
  resulting TD. Test nested and cross-model references and extension terms.
- [ ] Improve integration with Exposer so model-derived affordances can be
  bound to handlers without manually removing generated Forms.
- [ ] Investigate standard semantic vocabularies and reusable Thing Models
  (e.g. SAREF and Matter-inspired capability mappings) in a separate package
  or repository; do not hard-code smart-home semantics in the SDK.

## P1/P2: runtime and protocol bindings

### HTTP Consumer / Exposer

- [ ] Implement multi-property and all-property operations where advertised.
- [ ] Support asynchronous action invocation, status/query/cancel and
  appropriate response semantics; do not confuse accepted with completed.
- [ ] Expand response/media handling, additional responses and non-JSON
  encodings according to the HTTP binding and actual device needs.
- [x] Support dynamic gateway topology with ThingSet registration, replacement
  and removal. Clients can refetch and resubscribe after replacement.
- [ ] Review callback error mapping, method/route handling, resource limits,
  context cancellation and graceful shutdown.
- [ ] Consider a small transport binding interface when a second binding is
  implemented, rather than introducing a framework prematurely.

### SSE

- [ ] Verify exact supported SSE Profile revision and interoperability,
  including event names, content type, multiline framing and unsubscribe.
- [ ] Define initial state/read-after-subscribe and resynchronization behavior
  without claiming atomic snapshots where the device cannot provide them.
- [ ] Add optional reconnect/backoff, event IDs and replay only when supported
  by the server; explicitly report gaps and lost events.
- [ ] Evaluate batch observation/subscription and subscription/cancellation
  input parameters. Keep live-only delivery semantics explicit.
- [ ] Test connection setup timeout, cancellation, stalled writers,
  concurrent publication, disconnect cleanup, shutdown and queue limits.
  Extend fuzz coverage to SSE framing and bounded buffers.

### Additional bindings (P2, demand-driven)

- [ ] MQTT: topic/form mapping, request-response correlation, QoS, retained
  state, subscriptions, cancellation, security and third-party interop.
- [ ] CoAP: read/write/invoke, Observe, content formats and secure transport.
- [ ] Evaluate WebSocket only when a real use case and binding specification
  justify it. Reuse existing transport libraries rather than rewriting them.

## P2: downstream applications

- [ ] HomeKit bridge: consume discovered Things and map supported capabilities
  to HomeKit services, with stable IDs, confirmed state and availability.
- [ ] MCP adapter: list/describe Things, read/write properties and invoke
  actions using DataSchema; enforce authorization and scope device operations.
- [x] Registry panel: render controls from TD types for explicitly approved
  sources and display interaction errors.
- [ ] Extend the panel with live subscriptions and broader semantic mappings.
- [ ] Consider Matter Controller and Bridge as separate adapters, not SDK
  dependencies. No commitment to implement a Matter stack in this repository.

## Release and maintenance

- [ ] Add package/API examples covering authenticated devices, multiple
  gateways, directory discovery and event-driven automation.
- [ ] Establish coverage reporting and regression tests for each fixed issue;
  extend fuzz targets to TM, Forms, directory merge patch and SSE.
- [ ] Review dependency and schema provenance, project license, third-party
  notices, security reporting and release/versioning policy before public release.
- [ ] Keep README and design notes synchronized with implemented features;
  link each completed task to commits and passing tests.
- [ ] Track TD 2.0 and evolving binding/profile specifications without making
  draft changes a dependency of the stable 1.1 implementation.

## References

- [WoT Architecture 1.1](https://www.w3.org/TR/wot-architecture11/)
- [WoT Thing Description 1.1, including Thing Models](https://www.w3.org/TR/wot-thing-description11/)
- [WoT Discovery](https://www.w3.org/TR/wot-discovery/)
- [WoT Binding Templates](https://www.w3.org/TR/wot-binding-templates/)
- [WoT Profiles](https://www.w3.org/TR/wot-profile/)
- [W3C WoT testing](https://github.com/w3c/wot-testing)
- [Eclipse node-wot](https://github.com/eclipse-thingweb/node-wot)
- [Design and current implementation](design.md)
