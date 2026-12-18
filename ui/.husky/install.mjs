import { existsSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const checkoutRoot = new URL('../../', import.meta.url);

// A linked worktree has a .git file instead of a directory.
if (process.env.HUSKY === '0' || !existsSync(new URL('.git', checkoutRoot))) {
  process.exit(0);
}

try {
  const { default: install } = await import('husky');
  process.chdir(fileURLToPath(checkoutRoot));

  const message = install('ui/.husky');
  if (message) console.warn(message.trimEnd());
} catch (error) {
  // Hook installation is optional when dependencies or Git configuration are unavailable.
  console.warn(
    `Husky hook setup skipped: ${error instanceof Error ? error.message : String(error)}`,
  );
}
