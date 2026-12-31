import { controller } from './controls.js';

let session;
export const currentSession = () => session;

export function setup(host) {
  const power = $state({ outlets: {}, pending: {}, errors: {}, stale: false });
  session = { host, power, ...controller(host, power) };
}
