# WoT registry and panel

Run the embedded panel with Go 1.23 or later.

```sh
go run ./cmd/wot
```

Open `http://127.0.0.1:8080/`. The default listener accepts its exact literal loopback Host. With no management token set, the directory is read-only and device control is disabled. Start the server with a strong, freshly generated `WOT_PANEL_TOKEN` to enable registration. Use **访问令牌** to enter it. The panel retains the token in memory until the page is reloaded or closed. The server requires it on all directory and management requests while configured.

The directory keeps its standard endpoints and response formats. `GET /things` lists descriptions, `POST /things` creates an anonymous Thing, and `/things/{id}` handles get, identified upsert, merge patch and delete. Use a URL-encoded Thing ID for the path segment. Entries are in memory with the existing directory limits (1,024 entries, 1 MiB per description and 16 MiB of descriptions overall). Restarting the process clears registrations.

The panel lists and searches descriptions, edits registration JSON, and groups properties, actions and event descriptions. It renders boolean and enum selectors, number and text fields, and a JSON editor for complex inputs. Device status starts as unchecked, reflects interaction results and shows when an operation cannot reach an available device. Event definitions are displayed as metadata.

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

The operator supplies the exact Thing ID and the document URL as a base for form resolution. The panel uses the registered description from memory. It never fetches the document at the configured URL. The form URL must match the configured scheme, hostname and effective port, and its path must equal the configured path or sit beneath it. Use a dedicated path per source to limit which upstream routes an approved description can select. URLs with credentials, queries, fragments or ambiguous paths are rejected. Only GET is allowed for property reads, PUT or PATCH for writes, and POST for action invocation.

A DNS hostname requires a fixed `ip` so connections go to an operator-selected address. HTTPS verifies the configured hostname against the system trust store or the optional CA file. Relative CA paths resolve beside the config file. Unauthenticated HTTP is accepted only for literal loopback sources. For protected HTTPS sources the Consumer sends the source-specific bearer using the TD’s bearer declaration. The panel never forwards the browser’s authorization header, cookies or arbitrary requests. It ignores environment proxy settings and blocks redirects. Keep credentials out of TD documents, including their extensions and forms. Upstream credentials are supplied only in the server configuration environment and may differ between Things.

The CLI is for local operation on a trusted host. Keep it on loopback and use the exact origin shown on startup. It rejects unexpected Host and browser Origin values and does not enable CORS. All users with the management token have the same registry and control privileges.

## Management API

Property reads and writes and action invocation require the management token. Source configuration status follows the directory access policy. Values and action inputs are JSON. For an action with no input, send `null`.

| Request | Successful response |
| --- | --- |
| `GET /api/things/{id}` | `{"enabled":true}` for a registered and configured source. This checks configuration without contacting the source. |
| `GET /api/things/{id}/properties/{name}` | `{"value":…}` |
| `PUT /api/things/{id}/properties/{name}` | `204 No Content` |
| `POST /api/things/{id}/actions/{name}` | `{"value":…}` |

Authorization, source restrictions, invalid values and unavailable sources produce a JSON error. Directory-specific validation continues to use the standard directory responses.

## Synthetic acceptance

Run the Go checks from the repository root.

```sh
go test ./...
go test -race ./...
go vet ./...
go build ./...
go test ./api -run 'TestRegistryPanel|TestSourceIsolation|TestReadOnlyDefault' -count=5
node --check web/ui/panel.js
```

To try the same synthetic devices in a browser, start the interactive fixture in a terminal. It opens three temporary loopback listeners and runs for three minutes or until interrupted.

```sh
demo_dir=$(mktemp -d)
printf '%s\n' "$demo_dir/fixture.json"
WOT_BROWSER_FIXTURE="$demo_dir/fixture.json" go test ./api -run '^TestPanelBrowserFixture$' -count=1 -timeout 4m
```

Open the manifest’s `url` in a browser. Enter its synthetic `token` with **访问令牌**. To register each Thing, paste the manifest's `plug` and `sensor` JSON objects separately into **注册设备**. Read the plug's `on` property, write `true`, and read it again before invoking `reset`. The sensor reads `21.5 °C` and offers no write control. Narrow the browser to a phone-sized viewport and search for `sensor`.
