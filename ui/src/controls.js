import { call, deviceEvents, reader, watch } from './live.js';

export function blocked(printer, outlet, stale) {
  if (stale) return 'unreachable';
  if (outlet.state === 'unavailable') return outlet.blocked || 'unavailable';
  if (!printer?.actions?.includes('operate')) return 'denied';
  if (outlet.state === 'off') return '';
  if (!printer.connected) return 'offline';
  if (
    printer.dialog ||
    !['IDLE', 'READY', 'FINISHED', 'STOPPED'].includes(printer.state?.['/state'])
  ) {
    return 'busy';
  }
  let seen = false;
  for (const [path, temp] of Object.entries(printer.state)) {
    if (!path.startsWith('/tools/') || !path.endsWith('/nozzle_temp')) continue;
    if (!Number.isFinite(temp)) return 'temperature';
    if (temp > 50) return 'hot';
    seen = true;
  }
  if (!seen) return 'temperature';
  return outlet.blocked || '';
}

// One subscription and one timer serve the whole listing. Release both
// when leaving the last printer view. A new view always reads immediately.
export function controller(host, power) {
  let views = 0;
  let owner;
  let refresh;
  let generation = 0;

  function mount() {
    if (++views === 1) {
      owner = new AbortController();
      const signal = AbortSignal.any([owner.signal, host.signal]);
      power.stale = true;
      refresh = reader(
        signal,
        async () => {
          const started = generation;
          try {
            const outlets = await call(host, 'listPrinterPower', 'GET', '/power', {}, signal);
            return { started, outlets };
          } catch (error) {
            if (!signal.aborted && started === generation) power.stale = true;
            throw error;
          }
        },
        ({ started, outlets }) => {
          if (started !== generation) return;
          for (const id of Object.keys(power.errors)) {
            if (power.outlets[id]?.revision !== outlets[id]?.revision) delete power.errors[id];
          }
          power.outlets = outlets;
          power.stale = false;
        },
      );
      const timer = setInterval(refresh, 10_000);
      signal.addEventListener('abort', () => clearInterval(timer), { once: true });
      watch(
        { client: host.client, signal },
        [
          host.namespace + '.power.changed',
          host.namespace + '.mappings.changed',
          'com.prusa.connect.device.state.changed',
          'com.prusa.connect.device.job.started',
          'com.prusa.connect.device.job.settled',
          ...deviceEvents,
        ],
        refresh,
      );
    }
    return () => {
      if (--views === 0) owner.abort();
    };
  }

  async function change(id, on) {
    const outlet = power.outlets[id];
    if (
      !outlet ||
      power.pending[id] ||
      host.signal.aborted ||
      blocked(host.fleet.device(id), outlet, power.stale) ||
      on === (outlet.state === 'on')
    )
      return;
    power.pending[id] = true;
    delete power.errors[id];
    try {
      const result = await call(host, 'setPrinterPower', 'POST', '/power/{id}', {
        path: { id },
        body: { revision: outlet.revision, target: on ? 'on' : 'off' },
      });
      if (power.outlets[id]?.revision === result.revision) power.outlets[id] = result;
    } catch (error) {
      if (host.signal.aborted || power.outlets[id]?.revision !== outlet.revision) return;
      const message = error.body?.code || 'unconfirmed';
      // A lost response may mean the plug already changed. Wait for a new
      // reading before offering another command for this assignment.
      power.outlets[id] = { revision: outlet.revision, state: 'unavailable', blocked: message };
      power.errors[id] = message;
      setTimeout(() => {
        if (!host.signal.aborted && power.errors[id] === message) delete power.errors[id];
      }, 10_000);
    } finally {
      generation++;
      delete power.pending[id];
      void refresh();
    }
  }
  return { mount, change };
}

// PCL beta.4 does not expose telemetry slots. Move only our definition-list
// item, scoped to the card or page that owns this instance. A missing or
// hidden readings list leaves the switch in its original PCL outlet.
export function place(list) {
  const card = list.closest('[data-slot="printer-card"]');
  const root = card || list.closest('[data-slot="device-header"]')?.parentElement;
  if (!root || !CSS.supports('selector(:has(*))')) return;
  const section = card ? '[data-slot="card-content"]' : '[data-slot="detail-header"]';
  const readings = card
    ? ':scope > dl.grid:has(> div:not([data-module]) > dd)'
    : 'dl:has(> div:not([data-module]) > dd > [data-slot="badge"])';
  const item = list.firstElementChild;

  const observer = new MutationObserver(align);
  function align() {
    observer.disconnect();
    const container = root.querySelector(':scope > ' + section);
    const target = container?.querySelector(readings) || list;
    if (target.firstElementChild !== item) target.prepend(item);

    // PCL can replace the header or hide individual readings while mounted.
    observer.observe(root, { childList: true });
    if (container) observer.observe(container, { childList: true, subtree: true });
  }
  align();
  return () => {
    observer.disconnect();
    item.remove();
  };
}
