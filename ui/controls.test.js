import assert from 'node:assert/strict';
import { PassThrough } from 'node:stream';
import test from 'node:test';
import { setImmediate as settle } from 'node:timers/promises';
import { blocked, controller } from './src/controls.js';
import { choices } from './src/mappings.js';
import { continuityLost } from './src/live.js';

const idle = {
  connected: true,
  actions: ['operate'],
  state: { '/state': 'IDLE', '/tools/0/nozzle_temp': 50 },
};
const on = { state: 'on', revision: 'first' };
const off = { state: 'off', revision: 'first' };

test('settings search includes both names and IDs, only for free or current switches', () => {
  const switches = [
    { id: 'switch.b', name: 'Workshop' },
    { id: 'switch.a', name: 'Bench' },
    { id: 'switch.c', name: '' },
  ];
  const rows = [
    { id: 'one', entity: 'switch.a' },
    { id: 'two', entity: 'switch.b' },
  ];
  assert.deepEqual(choices(switches, rows, rows[0]), [
    { value: 'switch.a', label: 'Bench · switch.a' },
    { value: 'switch.c', label: 'switch.c' },
  ]);
  assert.deepEqual(choices([], rows, rows[1]), [{ value: 'switch.b', label: 'switch.b' }]);
  assert.deepEqual(
    choices(switches, rows, { id: 'three', entity: '' }).map((i) => i.value),
    ['switch.c'],
  );
});

test('only an operator can switch, including power-on for an offline printer', () => {
  assert.equal(blocked(idle, on, false), '');
  assert.equal(blocked(idle, off, true), 'unreachable');
  assert.equal(blocked({ ...idle, connected: false }, on), 'offline');
  assert.equal(blocked({ ...idle, connected: false }, off), '');
  assert.equal(blocked({ ...idle, actions: ['observe'] }, off), 'denied');
  assert.equal(blocked(idle, { state: 'unavailable' }), 'unavailable');
  assert.equal(blocked(idle, { ...on, blocked: 'temperature' }), 'temperature');
  for (const state of ['PRINTING', 'BUSY', 'PAUSED', 'UNKNOWN']) {
    assert.equal(blocked({ ...idle, state: { '/state': state } }, on), 'busy');
  }
  assert.equal(
    blocked({ ...idle, state: { ...idle.state, '/tools/3/nozzle_temp': 51 } }, on),
    'hot',
  );
});

test('idle controls stay locked without valid readings from all reported nozzles', () => {
  const noTemps = { ...idle, state: { '/state': 'IDLE' } };
  assert.equal(blocked(noTemps, on), 'temperature');
  assert.equal(blocked(noTemps, off), '');
  for (const value of [null, '25', NaN, undefined]) {
    const state = { ...idle.state, '/tools/1/nozzle_temp': value };
    assert.equal(blocked({ ...idle, state }, on), 'temperature');
  }
  assert.equal(blocked(idle, { ...on, blocked: 'job' }), 'job');
});

function fixture(t) {
  const owner = new AbortController();
  const events = new PassThrough({ objectMode: true });
  const calls = [];
  const client = {
    events({ types, signal }) {
      assert.ok(types.includes('test.power.changed'));
      assert.ok(types.includes('test.mappings.changed'));
      signal.addEventListener('abort', () => events.end(), { once: true });
      return events;
    },
    transport: {
      call(route, params, signal) {
        const reply = Promise.withResolvers();
        calls.push({ route, params, signal, ...reply });
        return reply.promise;
      },
    },
  };
  t.after(() => owner.abort());
  const host = { namespace: 'test', client, fleet: { device: () => idle }, signal: owner.signal };
  const power = { outlets: {}, pending: {}, errors: {} };
  return { events, calls, power, ...controller(host, power) };
}

test('cards share a serial reader and release their subscription on departure', async (t) => {
  const { mount, calls, events, power } = fixture(t);
  const first = mount();
  const second = mount();
  assert.equal(calls.length, 1);
  assert.equal(calls[0].route.path, '/api/v1/modules/test/power');
  for (const type of ['test.mappings.changed', 'test.power.changed', continuityLost])
    events.write({ type });
  await settle();
  calls[0].resolve({ printer: on });
  await settle();
  assert.equal(calls.length, 2);
  assert.equal(power.outlets.printer.state, 'on');
  first();
  assert.equal(calls[1].signal.aborted, false);
  second();
  assert.equal(calls[1].signal.aborted, true);
  calls[1].resolve({});
  await settle();
  assert.equal(power.outlets.printer.state, 'on');
});

test('a late read cannot overwrite the new state or send a second command', async (t) => {
  const { mount, change, calls, events, power } = fixture(t);
  mount();
  calls[0].resolve({ printer: on });
  await settle();
  events.write({ type: 'test.power.changed' });
  await settle();
  const switched = change('printer', false);
  await change('printer', false);
  assert.equal(calls.length, 3);
  assert.equal(calls[2].route.method, 'POST');
  assert.deepEqual(calls[2].params, {
    path: { id: 'printer' },
    body: { revision: 'first', target: 'off' },
  });
  calls[2].resolve(off);
  await switched;
  calls[1].resolve({ printer: on });
  await settle();
  assert.equal(power.outlets.printer.state, 'off');
  assert.equal(calls.length, 4);
  calls[3].resolve({});
  await settle();
  assert.deepEqual(power.outlets, {});
  await change('printer', true);
  assert.equal(calls.length, 4);
});

test('a lost command response locks just that outlet until a fresh read', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout', 'setInterval'] });
  const { mount, calls, power, change } = fixture(t);
  mount();
  calls[0].resolve({ printer: on, other: on });
  await settle();
  const switching = change('printer', false);
  calls[1].reject(new Error('response lost'));
  await switching;
  assert.equal(power.outlets.printer.state, 'unavailable');
  assert.equal(blocked(idle, power.outlets.other), '');
  await change('printer', false);
  assert.equal(calls.length, 3);
  assert.equal(calls[2].route.method, 'GET');
  calls[2].resolve({ printer: off, other: on });
  await settle();
  assert.equal(blocked(idle, power.outlets.printer), '');
  assert.equal(power.outlets.printer.state, 'off');
});

test('an unreachable module disables stale controls and reads again after recovery', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout', 'setInterval'] });
  const { mount, calls, power, change } = fixture(t);
  const stop = mount();
  calls[0].resolve({ printer: off });
  await settle();
  t.mock.timers.tick(10_000);
  calls[1].reject(new Error('offline'));
  await settle();
  assert.equal(power.stale, true);
  await change('printer', true);
  assert.equal(calls.length, 2);
  t.mock.timers.tick(1000);
  calls[2].resolve({ printer: on });
  await settle();
  assert.equal(power.stale, false);
  stop();
  t.mock.timers.tick(30_000);
  assert.equal(calls.length, 3);
});
