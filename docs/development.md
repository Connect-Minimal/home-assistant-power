# Developing Minimal Home Assistant Power

The [Go service](../internal/power) uses PCL’s authenticated extension protocol. Its [OpenAPI document](../internal/power/openapi.json) is embedded in the executable. The [Svelte UI](../ui/src) uses the host’s session, controls, theme, translations and event stream.

## Build and install locally

Use Go 1.27.5, Node.js 22.12 or later, npm, Make and `shasum`. From the repository root on the same OS and architecture as the demo server, run the following commands.

```sh
npm --prefix ui ci --ignore-scripts
make test
make build
(cd dist && shasum -a 256 -c checksums.txt)
```

Use a separate [PCL demo configuration](https://github.com/prusa3d/prusa-connect/blob/v0.1.0-beta.4/docs/src/content/docs/writing-your-first-module.md) with simulated printers. Point it at a mock Home Assistant service or test switches with no physical loads. Review [module.yaml](../module.yaml) and substitute your demo configuration path before installation.

```sh
prusa-connect module add home-assistant-power.connect-minimal.nebhale.com@0.1.0 \
  -config /path/to/demo.yaml -from "$PWD/dist" -approve
```

Open **Settings → Extensions → Minimal Home Assistant Power** and follow the [setup instructions](../README.md#connect-your-switches). PCL restarts the extension after a settings change. In beta.4 the view can temporarily say **Stopped** and omit the **Printer switches** tab until you reload.

## Configuration and access

PCL supplies the `ha_url` URL and `ha_token` secret to the Go process at startup. The host masks the saved token in the settings UI. Protect the PCL configuration file and backups, which may contain the token. A saved secret is retained when the URL alone changes. Enter a replacement token when switching servers.

The server calls the [Home Assistant REST API](https://developers.home-assistant.io/docs/api/rest/) with a bearer token. Use a trusted endpoint and HTTPS when possible. Plain HTTP exposes the token to anyone able to read that traffic. The client refuses redirects, credentials in URLs, query strings, fragments and ports outside the manifest. Home Assistant receives switch IDs and service calls. Printer identifiers, names, temperatures and print data stay in Connect Local.

| Route | What it does |
| --- | --- |
| `GET /switches` | Requires `configure_resource` on the sink resource kind. Lists visible printers, reads HA states and returns switch names and IDs. Other domains and attributes are discarded. |
| `PUT /mappings/{id}` | Checks the same permission, verifies the printer and entity, then atomically replaces one assignment. Send the revision from `GET /switches` even for an unassigned printer. An empty entity removes the assignment, even during an HA outage. |
| `GET /power` | Reads only mapped outlets for printers visible to the caller. Returns the state, assignment revision and any reason for blocking power-off. |
| `POST /power/{id}` | Checks `operate` on the printer, reserves the exact assignment and reads the outlet and printer again. Sends one explicit `switch.turn_on` or `switch.turn_off` request if needed. Verifies the result with bounded reads. |

All device lookups run under the request principal. No standing printer grant is needed. The private `switches.json` file holds the HA base URL and per-printer entity IDs and revisions. It contains no token. Saving an assignment at a different URL replaces the old address’s assignments. A switch remains reserved until cleared, including when its printer is retired.

Power-off requires a connected printer in `IDLE`, `READY`, `FINISHED` or `STOPPED`, no open dialog and at least one usable nozzle temperature. Missing, malformed or hot readings block power-off. The extension also uses `device.jobs` to check PCL’s job records. An open job or a failed lookup keeps the switch locked. A smart plug can change independently and the printer can start a job between the check and the HA call. The extension cannot interlock those two systems.

## Placement and refresh

The [printer card](screenshots/card.png) and [printer page](screenshots/header.png) both show the native switch and power icon before the nozzle temperature. The switch retains its accessible name and checked state. A warning icon and a description replace the switch when the outlet state is unknown.

PCL beta.4 exposes the `device_row` and `device_header` slots outside the telemetry lists. [The attachment](../ui/src/controls.js) moves only its own definition-list item to the start of the current printer’s readings. It watches for PCL replacing the list, restores the original placement if the readings disappear and removes the item on unmount. With no matching list, the switch stays beside the card status or below the page header. PCL’s row, table and camera views keep the native row placement.

[The card styles](../ui/src/Power.svelte) reserve a compact first column and let the readings share the remaining space. On narrow cards, the controls wrap into two rows. Check both the [card markup](https://github.com/prusa3d/prusa-connect/blob/v0.1.0-beta.4/packages/svelte/src/shell/printers/printer-card.svelte) and the [detail header](https://github.com/prusa3d/prusa-connect/blob/v0.1.0-beta.4/packages/svelte/src/shell/printer-detail/printer-detail-screen.svelte) on PCL upgrades.

One reader per browser session serves all mounted printer controls. PCL events trigger fresh authorized reads. A ten-second poll picks up changes made directly in HA. The last unmount stops the timer and subscription. Commands carry a target state and the revision the user saw. A stale revision, simultaneous command or reassignment in progress can’t redirect a command to another outlet. A failed command is never replayed by the extension.

PCL beta.4 supplies the Svelte 5.57.2 runtime. It initializes DOM operations on mount, so the build removes the compiler’s separate `svelte/internal/init-operations` import and rejects any remaining Svelte imports missing from PCL’s import map. When upgrading the compiler, compare the generated components with those built by the host’s compiler.

## Verification

- Run `make test` for the Go race detector and Node tests. The Go tests use a mock HTTP transport and a virtual clock. They never contact a live HA instance.
- With the PCL simulator, enter a URL and test token, save, reload and search by name and by entity ID. Verify that another domain never appears. Select with the mouse and keyboard, reload and clear an assignment. Restart the process and check persistence.
- Keep two printers assigned and another unassigned. Verify the [narrow card](screenshots/narrow-card.png), [narrow header](screenshots/narrow.png) and [dark theme](screenshots/header-dark.png). Select the switch, power icon and rest of the card separately. Hide and restore the telemetry lists in the test browser. Verify the switch returns to the first position on both views.
- Simulate paused and running jobs, a hot secondary tool, lost printer connectivity and an unavailable plug. Compare the disabled switch on the [printing card](screenshots/printing-card.png) and [printing header](screenshots/printing-header.png). Verify that none can trigger a power-off service call. Test delayed relay updates and a stale tab after remapping.
- Check the three states in [light mode](screenshots/power-states.png) and [dark mode](screenshots/power-states-dark.png). An idle printer and a printing printer should show the same green when powered on. The padlock should appear only while power-off is blocked.

## Release

The repository name is `Connect-Minimal/home-assistant-power`. The module path is `home-assistant-power.connect-minimal.nebhale.com` and the marketplace ID is `com.nebhale.connect-minimal.home-assistant-power`. Keep the executable prefix and handshake name aligned with `minimal-home-assistant-power`.

Keep the version in [module.yaml](../module.yaml), [module.go](../internal/power/module.go) and [openapi.json](../internal/power/openapi.json) in sync. [CI](../.github/workflows/ci.yml) checks format, dependencies, tests, the local build and checksums. Review updates to the compiler and marketplace builder against the target PCL release.

Before a first release, follow [Prusa’s trusted publishing guide](https://plugin-marketplace.prusa3d.com/docs/connect/github-actions). Register the extension, repository, `release.yml` and `release` environment. Restrict the GitHub environment to version tags and put the private signing key in its `PRUSA_CONNECT_EXTENSION_SIGNING_KEY` secret.

The [release workflow](../.github/workflows/release.yml) runs on a published GitHub release tagged `v<version>`. It checks ancestry and CI, submits the multi-platform build for marketplace review and attaches the archive to GitHub only if its digest matches the submitted package.
