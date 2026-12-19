import { render } from '@testing-library/react';
import { createElement, type ElementType } from 'react';
import { describe, expect, it } from 'vitest';
import fs from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import ts from 'typescript';

/**
 * Architecture guard for the `@mui/icons-material` root entry in
 * `remote-component.config.js` (#26052).
 *
 * Kanvas imports some icons from the package root, so the key must exist. It
 * lists those icons one by one, because requiring the package root bundles
 * every MUI icon. An icon missing from the entry is `undefined` inside Kanvas,
 * and neither `tsc` nor `next build` reports it.
 *
 * The config is parsed rather than imported: it is CommonJS that requires
 * TypeScript sources, which only the app bundler can load.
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

const config = ts.createSourceFile(
  CONFIG_PATH,
  fs.readFileSync(CONFIG_PATH, 'utf8'),
  ts.ScriptTarget.Latest,
  true,
);

function findRootEntry(node: ts.Node): ts.Expression | undefined {
  if (
    ts.isPropertyAssignment(node) &&
    ts.isStringLiteral(node.name) &&
    node.name.text === ROOT_PACKAGE
  ) {
    return node.initializer;
  }
  return ts.forEachChild(node, findRootEntry);
}

/** Maps each icon name in the root entry to the expression that provides it. */
function readRootEntry(): Map<string, string> {
  const entry = findRootEntry(config);
  if (!entry || !ts.isObjectLiteralExpression(entry)) {
    throw new Error(`'${ROOT_PACKAGE}' must be an object literal listing individual icons`);
  }
  return new Map(
    entry.properties.map((property) => {
      if (!ts.isPropertyAssignment(property)) {
        throw new Error(`Unsupported syntax in the root entry: ${property.getText()}`);
      }
      return [property.name.getText(), property.initializer.getText()];
    }),
  );
}

describe('remote-component @mui/icons-material root entry', () => {
  const entry = readRootEntry();

  it('contains every icon Kanvas imports from the package root', () => {
    expect([...entry.keys()]).toEqual(expect.arrayContaining(KANVAS_ROOT_ICONS));
  });

  it.each([...entry])('provides %s as a renderable icon', (name, expression) => {
    const iconPath = `${ROOT_PACKAGE}/${name}`;
    expect(expression).toBe(`require('${iconPath}').default`);

    const Icon = requireFromConfig(iconPath).default as ElementType;
    expect(Icon).toBeDefined();
    const { container } = render(createElement(Icon));
    expect(container.querySelector('svg')).not.toBeNull();
  });
});
