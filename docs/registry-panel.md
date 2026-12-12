# WoT registry and panel

Run the embedded panel with Go 1.23 or later.

```sh
go run ./cmd/wot
```

Open `http://127.0.0.1:8080/`. The default listener accepts its exact literal loopback Host. With no management token set, the directory is read-only and device control is disabled. Start the server with a strong, freshly generated `WOT_PANEL_TOKEN` to enable registration. Enter it on the **登录 WoT 注册中心** screen. The panel keeps the management token in per-tab session storage so a refresh can revalidate it. It clears the token on logout or authorization failure, and the browser normally clears it when the tab closes. Scripts on the same origin can access this storage. Use a dedicated panel origin and a trusted LAN, especially with private HTTP. Without a configured token, the panel opens the read-only directory automatically. The server requires it on all directory and management requests while configured.

The directory keeps its standard endpoints and response formats. `GET /things` lists descriptions, `POST /things` creates an anonymous Thing, and `/things/{id}` handles get, identified upsert, merge patch and delete. Use a URL-encoded Thing ID for the path segment. Entries are in memory with the existing directory limits (1,024 entries, 1 MiB per description and 16 MiB of descriptions overall). Restarting the process clears registrations.

The panel has three pages: Devices, Sources and Directory. Devices are grouped by origin with search and binding filters. Device detail loads readable HTTP JSON properties with at most four concurrent requests; it separates controls, reported readings, actions and device information. Boolean read/write properties use a switch after the initial read, other values use schema-driven inputs. Read timestamps are panel read times, not device report times. Sources displays configured bindings, not online status. Directory manages import, edit and removal of TD records. Observable properties update live; the Events section records up to 100 notifications received while the detail page is open. Event definitions without supported SSE forms remain visible as metadata. All assets are embedded, dependency-free ES modules; the CSP and credential handling remain unchanged.

## Configure device control

Pass `-config ./panel.json` with a separate binding for each approved Thing. This example uses a reserved hostname and documentation IP. Substitute operator-approved values and set the referenced environment variables before starting the process.

```json
{
  "listen": "127.0.0.1:8080",
  "token_env": "WOT_PANEL_TOKEN",
  "sources": [
    {
      "id": "urn:lab:plug",
      "url": "https://gateway.example/things/plug",
      "ip": "192.0.2.10",
      "token_env": "LAB_PLUG_TOKEN",
      "ca_file": "lab-ca.pem"
    }
  ]
}
```

The operator supplies the exact Thing ID and the document URL as a base for form resolution. The panel uses the registered description from memory. It never fetches the document at the configured URL. The form URL must match the configured scheme, hostname and effective port, and its path must equal the configured path or sit beneath it. Use a dedicated path per source to limit which upstream routes an approved description can select. URLs with credentials, queries, fragments or ambiguous paths are rejected. Only GET is allowed for property reads and SSE subscriptions, PUT or PATCH for writes, and POST for action invocation.

A DNS hostname requires a fixed `ip` so connections go to an operator-selected address. HTTPS verifies the configured hostname against the system trust store or the optional CA file. Relative CA paths resolve beside the config file. Unauthenticated HTTP is accepted only for literal loopback sources. For protected HTTPS sources the Consumer sends the source-specific bearer using the TD’s bearer declaration. The panel never forwards the browser’s authorization header, cookies or arbitrary requests. It ignores environment proxy settings and blocks redirects. Keep credentials out of TD documents, including their extensions and forms. Upstream credentials are supplied only in the server configuration environment and may differ between Things.

The CLI defaults to loopback. Use the exact origin shown on startup. It
rejects unexpected Host and browser Origin values and does not enable CORS.
All users with the management token have the same registry and control privileges.

## Direct HTTP on a trusted private network

For a trusted LAN and private subnet route, explicitly opt in and bind a single
RFC1918 IPv4 address with a fixed port. Set the management token as above. This
example serves `http://192.168.2.150:18080/`.

```json
{
  "listen": "192.168.2.150:18080",
  "allow_private_http": true
}
```

The embedded panel uses same-origin URLs for its assets, registry and
management requests. The browser sends the bearer token in plaintext HTTP,
including on the subnet router's LAN hop. Keep the listener off WAN interfaces
and out of public port forwarding. Retain the unit's peer restrictions on
systems where they are enforced. The server requires the configured Host and
checks the actual request origin. It ignores forwarded headers.

### Updating the existing loopback systemd deployment

Build the accepted commit for the host architecture and verify the checksum of
the staged binary. Back up the current root-owned binary and panel config
(`/usr/local/libexec/wot-registry/wot` and `/etc/wot-registry/panel.json`).
Save any in-memory registrations for replay before restarting. Install the
verified binary and update the panel JSON with the two settings above. Preserve
the root-only operator token file and the dedicated service identity.

For the known `192.168.2.150/24` LAN, the following dedicated
`/etc/systemd/system/wot-registry.service.d/30-private-http.conf` drop-in retains
the existing `IPAddressDeny=any` and loopback allow rule, and permits the
verified LAN subnet. If the router's source IP is confirmed, use its /32
instead when LAN clients need no direct access.

```ini
[Service]
IPAddressAllow=192.168.2.0/24
```

systemd checks the peer source on ingress and the peer destination on egress.
From the phone, test over Tailscale and verify the effective peer seen by the host.
If the router preserves the original phone address outside the known LAN range,
verify that address before adding its specific /32. Avoid allowing a guessed
Tailscale range. The Armbian host's own LAN address and the router's management
address do not establish the incoming peer address.
See [systemd IP access rules](https://www.freedesktop.org/software/systemd/man/256/systemd.resource-control.html).

Run `systemctl daemon-reload` and `systemctl restart wot-registry.service`.
Use `systemctl is-active wot-registry.service` and
`ss -ltn 'sport = :18080'` to verify the service and its exact LAN binding.
From an allowed client, check the panel, an unauthorized `GET /things` (401),
and an authorized `GET /things` (200). Replay saved TDs as needed.

To roll back, restore the saved binary and loopback JSON, remove only the
`30-private-http.conf` drop-in, reload systemd and restart the WoT unit. Verify
the listener is back on `127.0.0.1:18080` and replay saved registrations.

## Management API

Property reads and writes and action invocation require the management token. Source configuration status follows the directory access policy. Values and action inputs are JSON. For an action with no input, send `null`.

| Request | Successful response |
| --- | --- |
| `GET /api/sources` | Map of configured Thing IDs to gateway origins for grouping. |
| `GET /api/things/{id}` | `{"enabled":true}` for a registered and configured source. This checks configuration without contacting the source. |
| `GET /api/things/{id}/properties/{name}` | `{"value":…}` |
| `PUT /api/things/{id}/properties/{name}` | `204 No Content` |
| `POST /api/things/{id}/actions/{name}` | `{"value":…}` |
| `GET /api/things/{id}/live` | Authenticated SSE stream of property and event notifications. |

Authorization, source restrictions, invalid values and unavailable sources produce a JSON error. Directory-specific validation continues to use the standard directory responses.

## Synthetic acceptance

Run the Go checks from the repository root.

```sh
go test ./...
go test -race ./...
go vet ./...
go build ./...
go test ./api -run 'TestRegistryPanel|TestSourceIsolation|TestReadOnlyDefault' -count=5
node --input-type=module --check < web/ui/panel.js
node --test web/tests/*.test.mjs
```

To try the same synthetic devices in a browser, start the interactive fixture in a terminal. It opens three temporary loopback listeners and runs for three minutes or until interrupted.

```sh
demo_dir=$(mktemp -d)
printf '%s\n' "$demo_dir/fixture.json"
WOT_BROWSER_FIXTURE="$demo_dir/fixture.json" go test ./api -run '^TestPanelBrowserFixture$' -count=1 -timeout 4m
```

Open the manifest’s `url` in a browser. Enter its synthetic `token` on the login screen. To register each Thing, paste the manifest's `plug` and `sensor` JSON objects separately into **目录 → 导入 TD**. Open the plug detail, wait for the initial read, switch it on and verify the refreshed reading before invoking `reset`. The sensor reads `21.5 °C` and offers no write control. Narrow the browser to a phone-sized viewport and search for `sensor`.

## Synchronize a gateway collection

For the automatic MIoT and Zigbee adapters, configure one collection per
trusted gateway instead of one source per Thing. The management and gateway
tokens can have the same value. Anyone with that shared value can also
authenticate to the management panel.

```json
{
  "gateways": [
    {
      "name": "zigbee",
      "url": "https://gateway.example/things",
      "ip": "192.0.2.10",
      "token_env": "ZIGBEE_TOKEN",
      "ca_file": "zigbee-ca.pem"
    }
  ]
}
```

The CLI synchronizes all configured gateways on startup and every 30 seconds after each attempt. In **来源**, select **同步设备** to retry immediately. The server fetches the configured authenticated
collection using the pinned IP and TLS policy, validates every TD and requires
exactly one same-origin direct-child self link. It registers the descriptions
and creates per-Thing path-restricted bindings. There is no arbitrary browser
URL input, no automatic link traversal and no credential forwarding from the
browser. A complete snapshot removes missing gateway-owned registrations;
a nonzero `X-WoT-Skipped` count preserves existing records. Conflicts with
manual records or another gateway are rejected. Gateway-owned records cannot
be edited or removed through manual directory operations. Remove the old
manual source configuration and registration before moving that ID to a
collection. Registrations are in memory; the CLI reconstructs gateway-managed records on restart. Failed or partial collections preserve prior records. The Sources page shows last successful synchronization, skipped count and synchronization errors; these are not device online status. The browser refreshes collection pages periodically when idle, without replacing an open device detail or edit dialog. mDNS and directory-wide event monitoring remain pending.

The browser acceptance test in `web/tests/browser.mjs` exercises the
mobile and desktop layouts against a synthetic same-origin API, including
login, gateway synchronization, search, property read/write, action calls,
managed-record restrictions, live property/event updates, reconnect/readback, subscription cleanup and logout. Playwright is a CI-only development
dependency, not a deployed asset.

## Live device streams

The authenticated GET `/api/things/{id}/live` multiplexes advertised SSE property observations and event subscriptions. It accepts no upstream URL or credentials. Messages contain `kind`, `name`, `status` and `value`; `connected`, `disconnected` and `value` distinguish subscription lifecycle from device state. Streams are live-only, limited to 32 affordances per view, 128 upstream subscriptions per server and five minutes per connection. Heartbeats and bounded writes prevent idle or slow clients from monopolizing resources. The browser reconnects and reads current property values after reconnect; missed events are not replayed. A changed or removed TD terminates the stream with a change notice; return to the device list and refresh to load the new description. Individual upstream subscriptions retry independently with bounded exponential backoff. Ordinary HTTP operations use a separate connection pool.

## Physical gateway acceptance checklist

Synthetic CI validates the protocol and the browser, not the physical network.
Use the [Mi Home adapter](https://github.com/lsongdev/mihome-go/pull/2) and
[Zigbee adapter](https://github.com/lsongdev/zigbee-go/pull/4) branches with
`wot.expose_all: true`, stable gateway identities, HTTPS origins, certificates
and distinct credentials. Set the panel's trusted `gateways` entries to the
actual addresses. Never put tokens in URLs or screenshots.

- [ ] Both gateway collections synchronize at startup without manual TD import.
- [ ] Compare eligible device/endpoint counts with the native UIs; verify excluded and shared devices do not appear.
- [ ] Open a light or plug and change its state from the native UI or physical switch; verify WoT receives a live update without refresh.
- [ ] Change the same property from WoT; verify the physical result and readback.
- [ ] Open a Zigbee button's detail and press it repeatedly; verify each native event arrives in order and the UI retains the last 100 only.
- [ ] Interrupt a gateway connection, then restore it; verify the subscription reconnects and reads current values, with an explicit possible-event-loss notice.
- [ ] Add and remove an authorized test device; verify automatic directory reconciliation and cancellation of obsolete streams.
- [ ] Navigate away or log out; verify live connections close. Check both native UIs remain functional throughout.

Do not infer a device's physical state solely from connection or synchronization status.
