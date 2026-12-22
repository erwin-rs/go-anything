import { createServer } from 'node:http';
import { randomUUID } from 'node:crypto';

const port = Number(process.env.SERVER_PORT || process.env.PORT || 3000);
const host = process.env.SERVER_HOST || '127.0.0.1';
const notes = new Map();

function send(res, status, type, body) {
  res.writeHead(status, { 'Content-Type': type });
  res.end(body);
}

function sendJSON(res, status, value) {
  send(res, status, 'application/json', JSON.stringify(value));
}

const htmlPage = `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><title>Notes App</title></head>
<body><h1>Notes</h1><p>Migrated to Laravel for Go.</p></body>
</html>`;

const server = createServer(async (req, res) => {
  const url = new URL(req.url, `http://${host}:${port}`);
  const path = url.pathname.length > 1 ? url.pathname.replace(/\/+$/, '') : url.pathname;

  if (req.method === 'GET' && path === '/up') {
    return send(res, 200, 'text/plain; charset=utf-8', 'ok');
  }
  if (req.method === 'GET' && path === '/') {
    return send(res, 200, 'text/html; charset=utf-8', htmlPage);
  }
  if (req.method === 'GET' && path === '/api/notes') {
    return sendJSON(res, 200, { items: Array.from(notes.values()) });
  }
  if (req.method === 'POST' && path === '/api/notes') {
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    let payload;
    try {
      payload = JSON.parse(Buffer.concat(chunks).toString('utf8'));
    } catch {
      return sendJSON(res, 422, { error: 'invalid json' });
    }
    const title = typeof payload?.title === 'string' ? payload.title.trim() : '';
    if (!title || title.length > 120) {
      return sendJSON(res, 422, { error: 'title is required (1..120 chars)' });
    }
    const item = {
      id: randomUUID(),
      title,
      created_at: new Date().toISOString(),
    };
    notes.set(item.id, item);
    return sendJSON(res, 201, item);
  }
  if (path.startsWith('/api/notes/')) {
    const id = path.slice('/api/notes/'.length);
    if (req.method === 'GET') {
      const item = notes.get(id);
      if (!item) return sendJSON(res, 404, { error: 'not found' });
      return sendJSON(res, 200, item);
    }
    if (req.method === 'DELETE') {
      if (!notes.has(id)) return sendJSON(res, 404, { error: 'not found' });
      notes.delete(id);
      res.writeHead(204);
      return res.end();
    }
  }
  return sendJSON(res, 404, { error: 'not found' });
});

server.listen(port, host, () => {
  console.log(`legacy server listening on http://${host}:${port}`);
});
