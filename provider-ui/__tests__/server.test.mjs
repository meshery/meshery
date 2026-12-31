import assert from 'node:assert/strict';
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { after, before, test } from 'node:test';
import serverModule from '../server.js';

const { createServer } = serverModule;
let tmp;
let backend;
let server;

const listen = (s) => new Promise((resolve) => s.listen(0, '127.0.0.1', resolve));
const close = (s) =>
  new Promise((resolve) => {
    s.closeAllConnections();
    s.close(resolve);
  });

// http.request sends the path as written, so "../" is not normalized away first.
const get = (requestPath) =>
  new Promise((resolve, reject) => {
    const { port } = server.address();
    http
      .get({ host: '127.0.0.1', port, path: requestPath }, (res) => {
        let body = '';
        res.on('data', (chunk) => (body += chunk));
        res.on('end', () => resolve({ status: res.statusCode, body }));
      })
      .on('error', reject);
  });

before(async () => {
  tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'provider-ui-'));
  const root = path.join(tmp, 'out');
  fs.mkdirSync(path.join(root, 'auth'), { recursive: true });
  fs.writeFileSync(path.join(root, 'index.html'), 'home page');
  fs.writeFileSync(path.join(root, 'auth', 'login.html'), 'login page');
  fs.writeFileSync(path.join(tmp, 'secret.txt'), 'secret');
  fs.symlinkSync(path.join(tmp, 'secret.txt'), path.join(root, 'secret-link.txt'));
  fs.symlinkSync(tmp, path.join(root, 'outside'));

  backend = http.createServer((req, res) => res.end(`backend ${req.url}`));
  await listen(backend);
  server = createServer({ root, backend: `http://127.0.0.1:${backend.address().port}` });
  await listen(server);
});

after(async () => {
  await close(server);
  await close(backend);
  fs.rmSync(tmp, { recursive: true, force: true });
});

test('serves /provider pages with and without a trailing slash', async () => {
  const cases = [
    ['/provider', 'home page'],
    ['/provider/', 'home page'],
    ['/provider/auth/login', 'login page'],
    ['/provider/auth/login/', 'login page'],
  ];
  for (const [requestPath, body] of cases) {
    assert.deepEqual(await get(requestPath), { status: 200, body }, requestPath);
  }
});

test('forwards paths outside /provider to the backend', async () => {
  for (const requestPath of ['/', '/error', '/api/x?a=1', '/user/login', '/providerx']) {
    assert.deepEqual(await get(requestPath), { status: 200, body: `backend ${requestPath}` });
  }
});

test('rejects path traversal outside out/', async () => {
  for (const requestPath of ['/provider/../secret.txt', '/provider/%2e%2e%2fsecret.txt']) {
    assert.equal((await get(requestPath)).status, 403, requestPath);
  }
});

test('rejects symlinks outside out/', async () => {
  for (const requestPath of ['/provider/secret-link.txt', '/provider/outside/secret.txt']) {
    assert.equal((await get(requestPath)).status, 403, requestPath);
  }
});

test('returns 400 for malformed percent-encoding and keeps running', async () => {
  assert.equal((await get('/provider/%E0%A4%A')).status, 400);
  assert.equal((await get('/provider/')).status, 200);
});
