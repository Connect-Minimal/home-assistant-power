<script>
  import { onMount } from 'svelte';
  import { Badge, Spinner, Switch } from '@prusa/connect-ui/primitives';
  import { currentSession } from './session.js';
  import { blocked, place } from './controls.js';

  let { deviceId } = $props();
  const { host, power, mount, change } = currentSession();
  const { t } = host;
  const switchId = $props.id();
  const printer = $derived(host.fleet.device(deviceId));
  const outlet = $derived(power.outlets[deviceId]);
  const pending = $derived(power.pending[deviceId]);
  const error = $derived(power.errors[deviceId]);
  const reason = $derived(outlet && blocked(printer, outlet, power.stale));
  const name = $derived(
    t('power.label', { printer: printer?.name || printer?.serial || deviceId }),
  );
  const unknown = $derived(power.stale || outlet?.state === 'unavailable');
  const message = $derived(error || reason);
  const hint = $derived(message ? t('error.' + message) : name);

  onMount(mount);
</script>

{#if outlet && !printer?.retired}
  <dl class="placement" {@attach place}>
    <div class="power" data-module={host.namespace}>
      <dt class="sr-only">{name}</dt>
      <dd>
        <label for={switchId} title={hint} class={{ enabled: !pending && !reason }}>
          <Badge variant="outline" size="md" class="power-badge">
            {#if pending}
              <Spinner size="sm" tone="primary" />
            {:else}
              <svg
                aria-hidden="true"
                viewBox="0 0 24 24"
                width="14"
                height="14"
                fill="none"
                stroke="currentColor"
                stroke-width="2"
                stroke-linecap="round"
              >
                <path d="M12 2v10M5.6 5.6a9 9 0 1 0 12.8 0" />
              </svg>
            {/if}
            {#if !unknown}
              <span class="toggle">
                <Switch
                  id={switchId}
                  size="md"
                  aria-label={name}
                  aria-description={message ? hint : undefined}
                  aria-busy={!!pending}
                  disabled={!!pending || !!reason}
                  bind:checked={() => outlet.state === 'on', (next) => change(deviceId, next)}
                />
                {#if reason && outlet.state === 'on' && !pending}
                  <svg aria-hidden="true" class="lock" viewBox="0 0 8 10" fill="currentColor">
                    <path d="M1 4V3a3 3 0 0 1 6 0v1H5.5V3a1.5 1.5 0 0 0-3 0v1Z" />
                    <rect y="4" width="8" height="6" rx="1.5" />
                  </svg>
                {/if}
              </span>
            {/if}
            {#if unknown || error}
              <span class="warning text-destructive-text" role={error ? 'alert' : 'status'}>
                <svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="none"
                  stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                  <path d="M12 3 2 21h20L12 3ZM12 10v4m0 3v.1" />
                </svg>
                <span class="sr-only">{hint}</span>
              </span>
            {/if}
          </Badge>
        </label>
      </dd>
    </div>
  </dl>
{/if}

<style>
  .placement:empty {
    display: none;
  }
  :global([data-slot='device-row']) label {
    display: flex;
  }
  label.enabled,
  label.enabled :global([data-slot='switch']) {
    cursor: pointer;
  }
  .toggle {
    position: relative;
    display: flex;
    align-items: center;
  }
  /* PCL beta.4 inlines the switch-on token in its enabled rule. */
  .toggle :global([data-slot='switch']:disabled[data-state='checked']) {
    background-color: var(--color-switch-on, oklch(74.513513% 0.22027865 135.672252));
    color: white;
  }
  /* The left half of the track is clear when the thumb is on the right. */
  .lock {
    position: absolute;
    left: 12.5%;
    width: 0.4375rem;
    color: oklch(33% 0.075 140);
    pointer-events: none;
  }
  .power :global(.power-badge) {
    gap: 0.375rem;
    overflow: visible;
  }
  .power :global(.power-badge > svg) {
    width: 1.125rem;
    height: 1.125rem;
  }
  .warning {
    display: inline-flex;
    justify-content: center;
    min-width: 1.5rem;
  }
  :global([data-slot='device-row']) .power :global(.power-badge) {
    border: 0;
    padding: 0.125rem var(--spacing);
    gap: 0.3125rem;
  }
  /* A card's stretched navigation link covers ordinary content. Lift just
     the power button above it and match the neighboring telemetry boxes. */
  :global([data-slot='printer-card'] [data-slot='card-content'] > dl) .power {
    position: relative;
    z-index: 10;
    display: flex;
  }
  :global([data-slot='printer-card']) .power :is(dd, label),
  :global([data-slot='printer-card']) .power :global(.power-badge) {
    display: flex;
    width: 100%;
    height: 100%;
  }
  :global([data-slot='printer-card']) .power :global(.power-badge) {
    padding: var(--spacing) calc(1.5 * var(--spacing));
  }
  /* Reserve just the width of the switch. Let PCL's visible readings
     divide the remaining room, including when a column is hidden. */
  :global([data-slot='card-content'] > dl):has(> .power) {
    grid-template-columns: max-content;
    grid-auto-flow: column;
    grid-auto-columns: minmax(0, 1fr);
  }
  @container printer-card (max-width: 25rem) {
    :global([data-slot='card-content'] > dl):has(> .power:nth-last-child(4)) {
      grid-template-columns: repeat(2, minmax(0, 1fr));
      grid-auto-flow: row;
    }
  }
  @container printer-card (max-width: 33rem) {
    :global([data-slot='card-content'] > dl):has(> .power:nth-last-child(5)) {
      grid-template-columns: max-content repeat(2, minmax(0, 1fr));
      grid-auto-flow: row;
    }
    .power:nth-last-child(5) {
      grid-row: span 2;
    }
  }
  :global([data-slot='device-header']) .placement {
    container: power-header / inline-size;
    margin-block-start: calc(-3 * var(--spacing));
  }
  @container power-header (min-width: 40rem) {
    .power {
      margin-inline-start: calc(36 * var(--spacing));
    }
  }
</style>
