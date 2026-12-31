import { defineModule } from '@prusa/connect-ui/slots';
import Power from './power.js';
import Settings from './settings.js';
import { setup } from './session.js';

export default defineModule((host) => {
  setup(host);
  host.describeSetting?.('ha_url', {
    title: host.t('settings.url'),
    placeholder: async () => 'http://homeassistant.local:8123',
  });
  host.describeSetting?.('ha_token', { title: host.t('settings.token') });
  host.register.settings('switches', Settings);
  host.register.deviceHeader('power', Power);
  host.register.deviceRow('power', Power);
});
