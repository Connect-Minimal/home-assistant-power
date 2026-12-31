// PCL's import map supplies Svelte and the native controls at runtime.
import { cp, mkdir, readFile, writeFile } from 'node:fs/promises';
import { compile, compileModule } from 'svelte/compiler';

const src = new URL('./src/', import.meta.url);
const out = new URL('../dist/ui/', import.meta.url);
await mkdir(out, { recursive: true });
await cp(new URL('../module.yaml', import.meta.url), new URL('../module.yaml', out));
for (const name of ['index.js', 'live.js', 'mappings.js', 'controls.js', 'locales']) {
  await cp(new URL(name, src), new URL(name, out), { recursive: true });
}
for (const [source, target] of [
  ['Power.svelte', 'power.js'],
  ['Settings.svelte', 'settings.js'],
  ['session.svelte.js', 'session.js'],
]) {
  const code = await readFile(new URL(source, src), 'utf8');
  const options = { filename: source, generate: 'client' };
  const result = source.endsWith('.svelte')
    ? compile(code, { ...options, css: 'injected' })
    : compileModule(code, options);
  if (result.warnings.length) throw new Error(result.warnings.map((w) => w.message).join('\n'));
  // PCL beta.4 exposes a limited Svelte import map. A new compiler can
  // silently add runtime imports that would break every slot at load time.
  for (const [, name] of result.js.code.matchAll(/import [^;]*?['"](svelte[^'"]*)['"]/g)) {
    if (!['svelte', 'svelte/internal/client', 'svelte/internal/disclose-version'].includes(name)) {
      throw new Error('Unsupported PCL runtime import: ' + name);
    }
  }
  await writeFile(new URL(target, out), result.js.code);
}
