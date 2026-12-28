import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { launch, sleep } from './browser.mjs';
import { fakeAI } from './ai.mjs';

const root = dirname(dirname(fileURLToPath(import.meta.url)));
export const ADMIN = 'admin@example.test';

const SEEDS = {
  sheet: { 'sheet.json': '{"tabs":{"Budget":[["Item","Cost"],["Rent",10]]}}' },
  design: { 'design.json': '{"artboards":[{"name":"Home","kind":"web","html":"<h1>Hello</h1>"}]}' },
  doc: { 'doc.json': '{"markdown":"# Notes"}' },
  tasks: { 'tasks.json': '{"columns":[{"title":"To do"}],"cards":[{"column":0,"title":"Call the bank"}]}' },
  db: { 'db.json': '{"props":[{"name":"Status","type":"text"}],"views":[{"name":"Table","type":"table"}],"rows":[{"title":"First"}]}' },
};

const freePort = () => new Promise((ok, no) => {
  const s = createServer().once('error', no).listen(0, '127.0.0.1', () => { const { port } = s.address(); s.close(() => ok(port)); });
});

async function stop(proc, ms) {
  if (!proc || proc.exitCode !== null || proc.signalCode) return;
  const exited = new Promise((ok) => proc.once('exit', ok));
  proc.kill('SIGTERM');
  await Promise.race([exited, sleep(ms).then(() => proc.kill('SIGKILL'))]);
  await exited;
}

export async function startStack(people, settings = {}) {
  const dir = mkdtempSync(join(tmpdir(), 'artifold-e2e-')), data = join(dir, 'data');
  const stack = { dir, data };
  stack.close = async () => {
    stack.browser?.ws.close();
    await stop(stack.browser?.proc, 3000);
    await stop(stack.server, 5000);
    stack.ai?.close();
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
  };
  process.once('exit', () => {
    for (const proc of [stack.browser?.proc, stack.server]) proc?.kill('SIGKILL');
    rmSync(dir, { recursive: true, force: true });
  });
  try {
    mkdirSync(data);
    for (const [out, pkg] of [['artifold', './cmd/teampages'], ['seed', './e2e/seed']]) {
      execFileSync('go', ['build', '-o', join(dir, out), pkg], { cwd: root, stdio: ['ignore', 'inherit', 'inherit'] });
    }
    const port = await freePort();
    stack.app = `http://localhost:${port}`;
    const env = {
      PATH: process.env.PATH, HOME: dir, TMPDIR: dir, ...(process.env.TZ ? { TZ: process.env.TZ } : {}),
      TP_APP_ORIGIN: stack.app, TP_CONTENT_ORIGIN: `http://127.0.0.1:${port}`, TP_LISTEN_ADDR: `127.0.0.1:${port}`, TP_DATA_DIR: data, TP_ADMIN_EMAIL: ADMIN,
      TP_GOOGLE_CLIENT_ID: 'e2e', TP_GOOGLE_CLIENT_SECRET: 'e2e', TP_SIGNING_KEY: '5e'.repeat(32), TP_AI_ALLOW_PRIVATE: '1', SSL_CERT_FILE: join(dir, 'cert.pem'),
      ...settings,
    };
    const seed = (...args) => execFileSync(join(dir, 'seed'), args, { env, input: JSON.stringify(people) });
    seed('cert', dir);
    stack.accounts = JSON.parse(seed('users', data));
    stack.expire = (page) => seed('expire', data, page);
    stack.backup = () => seed('backup', data);
    stack.freshSession = (id) => String(seed('session', data, String(id)));
    stack.ai = await fakeAI({ key: readFileSync(join(dir, 'key.pem')), cert: readFileSync(join(dir, 'cert.pem')) });
    stack.server = spawn(join(dir, 'artifold'), { env, stdio: ['ignore', 'pipe', 'pipe'] });
    stack.log = '';
    for (const out of [stack.server.stdout, stack.server.stderr]) out.on('data', (chunk) => { stack.log += chunk; });
    for (let i = 0; !(await fetch(`${stack.app}/healthz`).catch(() => null)); i++) {
      if (i > 100 || stack.server.exitCode !== null) throw new Error(`the server did not start: ${stack.log}`);
      await sleep(100);
    }
    stack.browser = await launch(dir);
    return stack;
  } catch (err) {
    await stack.close();
    throw err;
  }
}

export class Journey {
  pages = [];

  constructor(stack, slug) {
    Object.assign(this, { stack, slug, keys: {}, mcpSessions: {} });
    this.ai = stack.ai;
  }

  email(who) {
    return who === 'admin' ? ADMIN : `${who}.${this.slug}@example.test`;
  }

  account(who) {
    return this.stack.accounts[this.email(who)];
  }

  async open(who, path = '/', options = {}) {
    const page = await this.stack.browser.open(who, { origin: this.stack.app, session: this.account(who)?.session, ...options });
    this.pages.push(page);
    await page.goto(path);
    return page;
  }

  visitor(path, options) {
    return this.open('a visitor', path, options);
  }

  async api(who, method, path, body) {
    const form = body instanceof FormData;
    const res = await fetch(`${this.stack.app}/api/v1${path}`, {
      method, body: form ? body : body && JSON.stringify(body),
      headers: { Authorization: `Bearer ${this.account(who).session}`, ...(body && !form && { 'Content-Type': 'application/json' }) },
    });
    const text = await res.text();
    if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${text}`);
    return text && JSON.parse(text);
  }

  async page(who, template, title) {
    const form = new FormData();
    form.set('template', template);
    form.set('title', title);
    return (await this.api(who, 'POST', '/pages', form)).id;
  }

  async upload(who, title, files, page) {
    const form = new FormData();
    form.set('title', title);
    if (page) form.set('base_version', String(page.version));
    for (const [name, body] of Object.entries(files)) form.append('files', new Blob([body]), name);
    return (await this.api(who, 'POST', page ? `/pages/${page.id}/versions` : '/pages', form)).id;
  }

  html(who, title, body, page) {
    return this.upload(who, title, { 'index.html': `<!doctype html><meta charset="utf-8"><title>${title}</title><body>${body}` }, page);
  }

  async blank(who, kind, title) {
    const template = { board: 'retro', sheet: 'ngan-sach', design: 'landing-page', doc: 'tai-lieu-trong', tasks: 'bang-viec', form: 'bieu-mau-khao-sat', db: 'co-so-du-lieu', dashboard: 'bang-dieu-khien' }[kind];
    const id = await this.page(who, template, title), token = (await this.api(who, 'GET', `/pages/${id}/frame-url`)).url;
    const shell = await (await fetch(token)).text();
    return this.upload(who, title, { ...SEEDS[kind], 'index.html': shell.replace(/<script src="_rt\/i18n[^>]*><\/script>/, '').replace(/<title>.*<\/title>/, `<title>${title}</title>`) });
  }

  share(owner, id, who, role = 'editor') {
    return this.api(owner, 'PUT', `/pages/${id}/shares`, { email: this.email(who), role });
  }

  async publicLink(who, id) {
    return new URL((await this.api(who, 'PUT', `/pages/${id}/public-link`)).public_url).pathname;
  }

  async tool(who, name, args) {
    this.keys[who] ??= (await this.api(who, 'POST', '/keys', { name: 'e2e' })).key;
    const call = async (body) => {
      const res = await fetch(`${this.stack.app}/mcp`, {
        method: 'POST', body: JSON.stringify({ jsonrpc: '2.0', ...body }),
        headers: { Authorization: `Bearer ${this.keys[who]}`, 'Content-Type': 'application/json', Accept: 'application/json, text/event-stream',
          ...(this.mcpSessions[who] && { 'Mcp-Session-Id': this.mcpSessions[who] }) },
      });
      const text = await res.text();
      this.mcpSessions[who] ??= res.headers.get('Mcp-Session-Id');
      if (!res.ok) throw new Error(`mcp ${name}: ${res.status} ${text}`);
      const line = text.split('\n').find((l) => l.startsWith('data:'));
      return line ? JSON.parse(line.slice(5)) : text && JSON.parse(text);
    };
    if (!this.mcpSessions[who]) {
      await call({ id: 1, method: 'initialize', params: { protocolVersion: '2025-06-18', capabilities: {}, clientInfo: { name: 'e2e', version: '1' } } });
      await call({ method: 'notifications/initialized' });
    }
    const { result, error } = await call({ id: 2, method: 'tools/call', params: { name, arguments: args } });
    if (error || result.isError) throw new Error(`mcp ${name}: ${JSON.stringify(error ?? result.content)}`);
    return result.structuredContent ?? result.content;
  }

  equal(got, want) {
    assert.deepEqual(got, want);
  }

  file(name, data) {
    const path = join(this.stack.dir, this.slug, name);
    mkdirSync(dirname(path), { recursive: true });
    writeFileSync(path, data);
    return path;
  }
}
