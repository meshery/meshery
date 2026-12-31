const http = require('http');
const fs = require('fs');
const path = require('path');
const httpProxy = require('http-proxy');

const port = process.env.PORT || 3000;
// Meshery server that handles /api and login/logout, same target as ui_dev_server.js
const backend = process.env.MESHERY_SERVER_URL || 'http://localhost:9081';
const isRoute = (pathname, route) => pathname === route || pathname.startsWith(`${route}/`);
const types = {
  '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css',
  '.json': 'application/json', '.png': 'image/png', '.svg': 'image/svg+xml',
  '.ico': 'image/x-icon', '.otf': 'font/otf', '.woff2': 'font/woff2', '.txt': 'text/plain',
};

// Builds the server without listening, so tests can choose the folder and backend.
function createServer({ root, backend }) {
  const proxy = httpProxy.createProxyServer({ target: backend });
  const lexicalRoot = path.resolve(root);
  let resolvedRoot;
  try {
    resolvedRoot = fs.realpathSync(lexicalRoot);
  } catch {
    resolvedRoot = lexicalRoot;
  }
  // Stop the upstream request when the client goes away, so streams do not stay open.
  proxy.on('proxyReq', (proxyReq, req, res) => {
    res.on('close', () => {
      if (!res.writableFinished) proxyReq.destroy();
    });
  });
  proxy.on('error', (err, req, res) => {
    if (res.headersSent || res.destroyed) return res.destroy();
    res.writeHead(502, { 'Content-Type': 'text/plain' });
    res.end('Could not reach the Meshery server');
  });

  return http.createServer((req, res) => {
    const pathname = req.url.split('?')[0];

    // This server owns only /provider. The Meshery server owns every other path.
    if (!isRoute(pathname, '/provider')) {
      return proxy.web(req, res);
    }

    // The build uses basePath "/provider", so remove that prefix.
    const urlPath = pathname.slice('/provider'.length) || '/';
    let decoded;
    try {
      decoded = decodeURIComponent(urlPath);
    } catch {
      res.writeHead(400);
      return res.end('Bad request');
    }

    if (decoded.includes('\0')) {
      res.writeHead(400);
      return res.end('Bad request');
    }

    let file = path.join(lexicalRoot, decoded).replace(/\/+$/, '');
    if (file !== lexicalRoot && !file.startsWith(lexicalRoot + path.sep)) {
      res.writeHead(403);
      return res.end();
    }

    // Next exports auth/login.html, so try adding .html when the exact path is missing.
    if (!fs.existsSync(file) && fs.existsSync(file + '.html')) file += '.html';
    if (fs.existsSync(file) && fs.statSync(file).isDirectory()) file = path.join(file, 'index.html');

    let resolvedFile;
    try {
      resolvedFile = fs.realpathSync(file);
    } catch {
      resolvedFile = null;
    }
    if (resolvedFile && resolvedFile !== resolvedRoot &&
        !resolvedFile.startsWith(resolvedRoot + path.sep)) {
      res.writeHead(403);
      return res.end();
    }

    fs.readFile(resolvedFile || file, (err, data) => {
      if (err) {
        res.writeHead(404);
        return res.end('Not found');
      }
      res.writeHead(200, { 'Content-Type': types[path.extname(file)] || 'application/octet-stream' });
      res.end(data);
    });
  });
}

if (require.main === module) {
  createServer({ root: path.join(__dirname, 'out'), backend }).listen(port, () => {
    console.log(`Serving out/ at http://localhost:${port}/provider/ (backend: ${backend})`);
  });
}

module.exports = { createServer };
