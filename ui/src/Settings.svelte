<script>
  import { onMount } from 'svelte';
  import {
    Button,
    Combobox,
    SettingsPane,
    SettingsRow,
    Spinner,
  } from '@prusa/connect-ui/primitives';
  import { currentSession } from './session.js';
  import { call, deviceEvents, reader, watch } from './live.js';
  import { choices } from './mappings.js';

  const { host } = currentSession();
  const { t } = host;
  let printers = $state([]);
  let switches = $state([]);
  let loading = $state(true);
  let problem = $state('');
  let saving = $state({});
  let notes = $state({});
  let generation = 0;
  const owner = new AbortController();
  const signal = AbortSignal.any([host.signal, owner.signal]);

  const refresh = reader(
    signal,
    async () => {
      const started = generation;
      loading = true;
      try {
        const data = await call(host, 'listPrinterSwitches', 'GET', '/switches', {}, signal);
        return { data, started };
      } catch (error) {
        if (error.status === 403) {
          return { data: { printers: [], problem: 'denied' }, started };
        }
        if (started === generation && !signal.aborted) problem = 'fleet';
        throw error;
      } finally {
        loading = false;
      }
    },
    ({ data, started }) => {
      if (started !== generation) return;
      printers = data.printers.sort((a, b) => a.name.localeCompare(b.name));
      switches = data.switches || [];
      problem = data.problem;
    },
  );

  // A save and its event normally arrive together. Discover HA entities
  // once for the pair, while still refreshing if the event was lost.
  let timer;
  function scheduleRefresh() {
    if (signal.aborted || timer || Object.keys(saving).length) return;
    timer = setTimeout(() => {
      timer = undefined;
      void refresh();
    }, 200);
  }
  signal.addEventListener('abort', () => clearTimeout(timer), { once: true });

  onMount(() => {
    watch(
      { client: host.client, signal },
      [host.namespace + '.mappings.changed', ...deviceEvents],
      refresh,
      scheduleRefresh,
    );
    return () => owner.abort();
  });

  async function save(row, entity = '') {
    const { id, revision } = row;
    if (saving[id] || entity === row.entity) return;
    saving[id] = true;
    delete notes[id];
    try {
      const result = await call(host, 'mapPrinterSwitch', 'PUT', '/mappings/{id}', {
        path: { id },
        body: { entity, revision },
      });
      const current = printers.find((item) => item.id === id);
      if (current) Object.assign(current, result);
      notes[id] = 'saved';
      setTimeout(() => {
        if (notes[id] === 'saved') delete notes[id];
      }, 2500);
    } catch (error) {
      notes[id] = error.body?.code || 'storage';
    } finally {
      delete saving[id];
      generation++;
      scheduleRefresh();
    }
  }
</script>

<SettingsPane title={t('settings.title')} description={t('settings.help')}>
  {#snippet headerEnd()}
    <Button variant="ghost" size="sm" onclick={refresh} disabled={loading}>
      {#if loading}<Spinner size="sm" />{/if}
      {t('settings.refresh')}
    </Button>
  {/snippet}
  <div class="rows">
    {#if problem}
      <p class="text-sm text-destructive-text" role="alert">{t('error.' + problem)}</p>
    {:else if !loading && !switches.length}
      <p class="text-sm text-muted-foreground">{t('settings.noSwitches')}</p>
    {:else if !loading && !printers.length}
      <p class="text-sm text-muted-foreground">{t('settings.noPrinters')}</p>
    {/if}
    {#each printers as row (row.id)}
      <SettingsRow
        label={row.name}
        description={row.retired
          ? t('settings.retired')
          : row.model !== row.name
            ? row.model
            : undefined}
      >
        {#snippet control()}
          <div class="field">
            {#if row.retired || problem || !switches.length}
              <div class="summary text-sm text-muted-foreground">
                <span>{row.entity || t('settings.none')}</span>
                {#if row.entity}
                  <Button variant="link" disabled={!!saving[row.id]} onclick={() => save(row)}>
                    {t('settings.clear')}
                  </Button>
                {/if}
              </div>
            {:else}
              <div inert={!!saving[row.id]}>
                <Combobox
                  label={t('settings.forPrinter', { printer: row.name })}
                  items={choices(switches, printers, row)}
                  value={row.entity || undefined}
                  noneLabel={t('settings.none')}
                  placeholder={t('settings.none')}
                  onPick={(value) => save(row, value)}
                />
              </div>
            {/if}
            {#if saving[row.id] || notes[row.id] === 'saved'}
              <span class="note text-xs text-muted-foreground" role="status">
                {t(saving[row.id] ? 'settings.saving' : 'settings.saved')}
              </span>
            {:else if notes[row.id] || (row.entity && !problem && !switches.some((s) => s.id === row.entity))}
              <span class="note text-xs text-destructive-text" role="alert">
                {t('error.' + (notes[row.id] || 'missing'))}
              </span>
            {/if}
          </div>
        {/snippet}
      </SettingsRow>
    {/each}
  </div>
</SettingsPane>

<style>
  .rows {
    display: grid;
    gap: 1.75rem;
    padding: var(--spacing-panel-padding, 1.5rem);
    overflow-wrap: anywhere;
  }
  .field {
    width: 100%;
    min-width: 0;
    position: relative;
  }
  .field :global(input) {
    text-overflow: ellipsis;
    padding-inline-end: 2rem;
  }
  .summary {
    display: flex;
    align-items: center;
    gap: 1rem;
  }
  .note {
    display: block;
    margin-block-start: 0.25rem;
  }
  .note[role='status'] {
    position: absolute;
  }
  @container pane (max-width: 36rem) {
    .rows {
      padding: 1rem;
    }
    .rows :global([data-slot='settings-row']) {
      display: grid;
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
