import { render } from '@testing-library/react';
import { createElement, type ElementType } from 'react';
import { describe, expect, it } from 'vitest';
import fs from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

/**
 * Architecture guard for the `@mui/icons-material` root entry in
 * `remote-component.config.js` (#26052).
 *
 * Kanvas imports some icons from the package root, so the key must exist. It
 * lists those icons one by one, because requiring the package root bundles
 * every MUI icon. An icon missing from the entry is `undefined` inside Kanvas,
 * and neither `tsc` nor `next build` reports it.
 *
 * The config is evaluated with an injected `require` rather than imported: it is
 * CommonJS that requires TypeScript sources, which only the app bundler can
 * load. Icon modules load for real; every other dependency is an empty object.
 */

const ROOT_PACKAGE = '@mui/icons-material';

// Icons Kanvas reads from the package root, taken from its published bundle
// (meshery-extensions-packages v1.0.88-1). This list is a snapshot: the test
// cannot see new Kanvas releases. To update it, download
// provider-meshery.tar.gz from the latest release at
// https://github.com/meshery-extensions/meshery-extensions-packages/releases,
// find the variable assigned from `require("@mui/icons-material")` in
// provider/navigator/meshmap/index.js, and list every property read from it.
const KANVAS_ROOT_ICONS = [
  'Cancel',
  'CloudOff',
  'FindInPage',
  'GetApp',
  'GitHub',
  'HelpOutlined',
  'History',
  'Security',
  'Send',
  'Settings',
];

const CONFIG_PATH = path.resolve(
  path.dirname(fileURLToPath(import.meta.url)),
  '../../remote-component.config.js',
);
const requireFromConfig = createRequire(CONFIG_PATH);

type RemoteComponentConfig = { resolve: Record<string, Record<string, ElementType>> };

function loadConfig() {
  const requested: string[] = [];
  const configModule = { exports: {} as RemoteComponentConfig };
  const injectedRequire = (id: string): unknown => {
    requested.push(id);
    return id.startsWith(`${ROOT_PACKAGE}/`) ? requireFromConfig(id) : {};
  };
  new Function('module', 'exports', 'require', fs.readFileSync(CONFIG_PATH, 'utf8'))(
    configModule,
    configModule.exports,
    injectedRequire,
  );
  return { rootEntry: configModule.exports.resolve[ROOT_PACKAGE] ?? {}, requested };
}

describe('remote-component @mui/icons-material root entry', () => {
  const { rootEntry, requested } = loadConfig();
  const iconNames = [...new Set([...KANVAS_ROOT_ICONS, ...Object.keys(rootEntry)])];

  it('provides exactly the Kanvas root icons, no more', () => {
    expect(Object.keys(rootEntry).sort()).toEqual([...KANVAS_ROOT_ICONS].sort());
  });

  it.each(iconNames)('provides %s as a renderable icon', (name) => {
    const Icon = rootEntry[name];
    expect(Icon).toBeDefined();
    const { container } = render(createElement(Icon));
    expect(container.querySelector('svg')).not.toBeNull();
  });

  it('never requires the whole icon package', () => {
    expect(requested).not.toContain(ROOT_PACKAGE);
  });
});
