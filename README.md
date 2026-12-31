<img src="docs/brand/connect-minimal.svg" alt="Connect Minimal" width="212">

# <img src="docs/brand/minimal-home-assistant-power.svg" alt="" width="30"> Minimal Home Assistant Power

Turn a printer’s smart plug on or off from **Prusa Connect Local**. The power control appears just left of the nozzle temperature on both the printer page and the card. Printers without a switch stay as they are.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/header-dark.png">
  <img src="docs/screenshots/header.png" alt="CORE One header with the power switch on, just before the nozzle and bed temperatures">
</picture>

Select the power icon or the switch once. The switch shows the outlet state reported by Home Assistant. You can turn a printer on while it’s offline in Connect Local.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/off-dark.png">
  <img src="docs/screenshots/off.png" width="445" alt="MK4S printer card with the power switch off, first in the row of readings">
</picture>

A **padlock** on the green switch means power is on and you can’t turn it off. Hover over the control to see why.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/printing-card-dark.png">
  <img src="docs/screenshots/printing-card.png" width="445" alt="CORE One printing with a padlock on the green power switch">
</picture>

Power-off is blocked during a print, a pause or another busy state. The printer must be connected, have no open dialog and report a temperature of **50 °C or below** for every nozzle it reports. The extension also checks for an open print job. If any of these checks fail, it leaves power on.

## Connect your switches

1. Open **Settings → Extensions → Minimal Home Assistant Power**. Enter the Home Assistant base URL reachable from the Connect Local server, such as `http://homeassistant.local:8123`. Use HTTPS where available.
2. Create a long-lived access token under **Security** in your Home Assistant profile. Paste it in **Long-lived access token** and select **Save**. Reload the page after the extension restarts.
3. Open **Printer switches**. Search by name or entity ID beside each printer. Only `switch.*` entities appear. Select a switch to save it immediately.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/settings-dark.png">
  <img src="docs/screenshots/settings.png" alt="Search for outlet next to the XL. Two printers already have switches and another has No switch.">
</picture>

Choose **No switch** to remove an assignment. Each switch can belong to one printer. To move it, clear its old assignment first. **Refresh** picks up new Home Assistant entities.

Verify that each switch controls only the intended printer. The extension can’t identify what’s physically plugged in. Changing the Home Assistant URL starts with an empty list of assignments for the new address.
