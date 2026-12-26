import { spawn } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, writeFileSync } from 'node:fs';
import { homedir } from 'node:os';
import { join } from 'node:path';
import * as dom from './dom.mjs';

export const sleep = (ms) => new Promise((done) => setTimeout(done, ms));
export const PATIENCE = Number(process.env.E2E_PATIENCE ?? 10000);

export function findChrome() {
  const cache = join(homedir(), 'Library/Caches/ms-playwright');
  const shells = existsSync(cache) ? readdirSync(cache).filter((d) => d.startsWith('chromium_headless_shell-'))
    .map((d) => join(cache, d, 'chrome-headless-shell-mac-arm64/chrome-headless-shell')) : [];
  const known = [process.env.E2E_CHROME, ...shells, '/usr/bin/google-chrome', '/usr/bin/chromium', '/usr/bin/chromium-browser',
    '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'];
  const found = known.find((path) => path && existsSync(path));
  if (!found) throw new Error('no Chrome found; set E2E_CHROME to its path');
  return found;
}

const HEADER = 90;
const KEYS = {
  Enter: [13, 'Enter', '\r'], Tab: [9, 'Tab'], Escape: [27, 'Escape'], Backspace: [8, 'Backspace'], Delete: [46, 'Delete'], Space: [32, 'Space', ' '],
  ArrowLeft: [37, 'ArrowLeft'], ArrowUp: [38, 'ArrowUp'], ArrowRight: [39, 'ArrowRight'], ArrowDown: [40, 'ArrowDown'], Home: [36, 'Home'], End: [35, 'End'],
  PageUp: [33, 'PageUp'], PageDown: [34, 'PageDown'],
};
const MODIFIERS = { Alt: 1, Control: 2, Meta: 4, Shift: 8 };
const source = `({${Object.values(dom).map((fn) => fn.toString().replace(/^function /, '')).join(',')}})`;
const query = (q) => {
  const it = typeof q === 'string' || q instanceof RegExp ? { name: q } : { ...q };
  if (it.name instanceof RegExp) return { ...it, name: it.name.source, re: true };
  return it;
};
const told = (q) => typeof q === 'string' ? `“${q}”` : q instanceof RegExp ? String(q) : JSON.stringify(q, (_, v) => v instanceof RegExp ? String(v) : v);

class Connection {
  #id = 0;
  #waiting = new Map();
  handlers = new Set();

  static async open(url) {
    const c = new Connection();
    c.ws = new WebSocket(url);
    await new Promise((ok, no) => { c.ws.onopen = ok; c.ws.onerror = () => no(new Error('cannot reach Chrome')); });
    c.ws.onmessage = ({ data }) => c.#receive(JSON.parse(data));
    c.ws.onclose = ({ code, reason }) => c.#lose(`the connection to Chrome was cut (${code} ${reason})`);
    return c;
  }

  #lose(why) {
    this.lost = why;
    for (const { no, method, timer } of this.#waiting.values()) clearTimeout(timer), no(new Error(`${method}: ${why}`));
    this.#waiting.clear();
  }

  #receive(msg) {
    const call = this.#waiting.get(msg.id);
    if (!call) return this.handlers.forEach((fn) => fn(msg));
    this.#waiting.delete(msg.id);
    clearTimeout(call.timer);
    if (msg.error) call.no(new Error(`${call.method}: ${msg.error.message}`));
    else call.ok(msg.result);
  }

  send(method, params = {}, sessionId) {
    return new Promise((ok, no) => {
      if (this.lost) return no(new Error(`${method}: ${this.lost}`));
      const id = ++this.#id;
      const timer = setTimeout(() => { this.#waiting.delete(id); no(new Error(`${method}: no answer from Chrome`)); }, 20000);
      this.#waiting.set(id, { ok, no, method, timer });
      this.ws.send(JSON.stringify({ id, method, params, sessionId }));
    });
  }
}

class Scope {
  constructor(page, parent, pick) {
    Object.assign(this, { page, parent, pick });
  }

  frame(title) {
    return new Scope(this.page, this, title);
  }

  async session() {
    if (!this.parent) return this.page.root;
    const parent = await this.parent.session();
    let why = 'none is attached';
    const kids = [...this.page.sessions.values()].filter((s) => s.parent === parent.id && s.type === 'iframe');
    for (const kid of kids.reverse()) {
      const owner = await this.page.owner(parent, kid).catch((err) => { why = err.message; });
      if (owner && (this.pick === undefined || owner.title === this.pick)) return { ...kid, owner };
    }
    for (const target of await this.page.inside(parent)) {
      const owner = await this.page.owner(parent, { target }).catch((err) => { why = err.message; });
      if (!owner || (this.pick !== undefined && owner.title !== this.pick)) continue;
      const { executionContextId: context } = await this.page.send('Page.createIsolatedWorld', { frameId: target }, parent.id);
      return { id: parent.id, target, context, owner };
    }
    throw new Error(`no frame ${this.pick ?? ''} yet: ${why}`);
  }

  async eval(fn, ...args) {
    const { id, context } = await this.session();
    const expression = `(${fn}).apply(${source}, ${JSON.stringify(args)})`;
    const r = await this.page.send('Runtime.evaluate', { expression, contextId: context, awaitPromise: true, returnByValue: true }, id);
    if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description ?? r.exceptionDetails.text);
    return r.result.value;
  }

  async until(what, check, ms = PATIENCE) {
    const end = Date.now() + ms;
    let last;
    for (;;) {
      try {
        const v = await check();
        if (v) return v;
        last = undefined;
      } catch (err) { last = err; }
      if (Date.now() > end) throw new Error(`${this.page.who}: ${what}${last ? ` (${last.message})` : ''}`);
      await sleep(40);
    }
  }

  async outward([x, y]) {
    if (!this.parent) return [x, y];
    const { owner } = await this.session();
    return this.parent.outward([owner.x + x * owner.scale, owner.y + y * owner.scale]);
  }

  async reveal([x, y]) {
    if (!this.parent) return;
    const [{ owner }, parent] = [await this.session(), await this.parent.session()];
    await this.page.send('DOM.scrollIntoViewIfNeeded', { backendNodeId: owner.node, rect: { x: x - 60, y: y - 90, width: 120, height: 180 } }, parent.id);
    const now = (await this.session()).owner, at = now.y + y * now.scale;
    if (!this.parent.parent && at < HEADER) await this.parent.eval((by) => scrollBy(0, by), at - 2 * HEADER);
    await this.parent.reveal([now.x + x * now.scale, at]);
  }

  async uncovered([x, y]) {
    if (!this.parent) return true;
    const { owner } = await this.session(), px = owner.x + x * owner.scale, py = owner.y + y * owner.scale;
    const over = await this.parent.eval((a, b, title) => {
      const el = document.elementFromPoint(a, b);
      return el?.tagName === 'IFRAME' && el.title === title ? '' : `<${el?.tagName.toLowerCase()} class="${el?.getAttribute('class') ?? ''}">`;
    }, px, py, owner.title);
    if (over) throw new Error(`the frame is covered by ${over}`);
    return this.parent.uncovered([px, py]);
  }

  async point(q, fx = 0.5, fy = 0.5) {
    let before = '';
    return this.until(`cannot reach ${told(q)}`, async () => {
      const hit = await this.eval(function (...a) { return this.aim(...a); }, query(q), fx, fy);
      if (hit.why) throw new Error(hit.why);
      if (hit.covered) throw new Error(`covered by ${hit.covered}`);
      if (hit.disabled) throw new Error('disabled');
      await this.reveal([hit.x, hit.y]);
      const at = await this.outward([hit.x, hit.y]), now = JSON.stringify([hit.box, at]);
      if (now !== before) { before = now; throw new Error('still moving'); }
      await this.uncovered([hit.x, hit.y]);
      return at;
    });
  }

  async spot(x, y) {
    await this.reveal([x, y]);
    await this.uncovered([x, y]);
    return this.outward([x, y]);
  }

  async box(q) {
    return this.until(`cannot find ${told(q)}`, async () => {
      const hit = await this.eval(function (...a) { return this.aim(...a); }, query(q), 0.5, 0.5);
      if (hit.why) throw new Error(hit.why);
      const [x, y, w, h] = hit.box, [[left, top], [right, bottom]] = await Promise.all([this.outward([x, y]), this.outward([x + w, y + h])]);
      return { x: left, y: top, w: right - left, h: bottom - top };
    });
  }

  async click(q, options = {}) {
    await this.page.clickAt(await this.point(q, options.fx, options.fy), options);
  }

  async hover(q) {
    await this.page.moveTo(await this.point(q));
  }

  async fill(q, text) {
    await this.click(q);
    await this.page.command('selectAll');
    if (text) await this.page.type(text);
    else await this.page.press('Backspace');
  }

  async set(q, value) {
    await this.until(`cannot set ${told(q)}`, async () => {
      const r = await this.eval(function (...a) { return this.setValue(...a); }, query(q), value);
      if (r.why) throw new Error(r.why);
      return true;
    });
  }

  async upload(q, files) {
    const { id } = await this.session();
    await this.until(`cannot choose files for ${told(q)}`, async () => {
      const expression = `document.querySelector(${JSON.stringify(q.css)})`;
      const { result } = await this.page.send('Runtime.evaluate', { expression }, id);
      if (!result.objectId) throw new Error('no such field');
      await this.page.send('DOM.setFileInputFiles', { files, objectId: result.objectId }, id);
      return true;
    });
  }

  text(css) {
    return this.eval(function (...a) { return this.visibleText(...a); }, css);
  }

  async see(want, { css, ms } = {}) {
    let last = '';
    const has = (s) => want instanceof RegExp ? want.test(s) : s.includes(want);
    try {
      await this.until('', async () => has(last = await this.text(css)), ms);
    } catch (err) {
      throw new Error(`${this.page.who} does not see ${told(want)}${css ? ` in ${css}` : ''}${/\((.+)\)$/s.exec(err.message)?.[0] ?? ''}; on screen: ${last.replace(/\s+/g, ' ').slice(0, 600)}`);
    }
    return last;
  }

  async gone(want, { css, ms } = {}) {
    await this.until(`still sees ${told(want)}`, async () => {
      const s = await this.text(css);
      return want instanceof RegExp ? !want.test(s) : !s.includes(want);
    }, ms);
  }

  async has(q, ms) {
    await this.until(`cannot find ${told(q)}`, async () => {
      const why = await this.eval(function (a) { return this.locate(a).why; }, query(q));
      if (why) throw new Error(why);
      return true;
    }, ms);
  }

  async hasNot(q, ms) {
    await this.until(`still finds ${told(q)}`, () => this.eval(function (a) { return Boolean(this.locate(a).why); }, query(q)), ms);
  }

  async value(q, want, ms) {
    let got;
    await this.until(`${told(q)} never holds ${told(want)}`, async () => {
      got = await this.eval(function (a) { const { el } = this.locate(a); return (el?.control ?? el)?.value; }, query(q));
      if (want instanceof RegExp ? want.test(got) : got === want) return true;
      throw new Error(`it holds ${JSON.stringify(got)}`);
    }, ms);
    return got;
  }

  count(css) {
    return this.eval((c) => document.querySelectorAll(c).length, css);
  }

  async counts(css, n, ms) {
    await this.until(`never shows ${n} × ${css}`, async () => {
      const got = await this.count(css);
      if (got !== n) throw new Error(`shows ${got}`);
      return true;
    }, ms);
  }
}

const cutOff = (offline) => ['Network.emulateNetworkConditions', { offline, latency: 0, downloadThroughput: -1, uploadThroughput: -1 }];

export class Page extends Scope {
  sessions = new Map();
  workers = {};
  errors = [];
  console = [];
  dialogs = [];
  answer = true;
  #mouse = [0, 0];

  constructor(browser, who, options) {
    super();
    Object.assign(this, { page: this, browser, who, options });
  }

  send(method, params, id = this.root.id) {
    return this.browser.send(method, params, id);
  }

  async start(target, context) {
    this.context = context;
    this.target = target;
    const { sessionId } = await this.browser.send('Target.attachToTarget', { targetId: target, flatten: true });
    this.root = { id: sessionId, target, type: 'page' };
    this.listener = (msg) => this.#event(msg);
    this.browser.handlers.add(this.listener);
    await this.#prepare(this.root);
    const { width = 1280, height = 800, phone, dark, lang } = this.options;
    await this.send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 1, mobile: Boolean(phone) });
    await this.send('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-color-scheme', value: dark ? 'dark' : 'light' }, { name: 'prefers-reduced-motion', value: 'reduce' }] });
    if (lang) await this.send('Emulation.setUserAgentOverride', { userAgent: this.browser.userAgent, acceptLanguage: lang });
  }

  async #prepare(session) {
    this.sessions.set(session.id, session);
    const quiet = (method, params) => this.browser.send(method, params, session.id).catch(() => {});
    const resume = () => this.send('Runtime.runIfWaitingForDebugger', {}, session.id)
      .catch((err) => this.console.push(`harness: ${session.type} ${session.url ?? ''} was not resumed: ${err.message}`));
    await Promise.all([quiet('Runtime.enable'), quiet('Page.enable'), quiet('DOM.enable'), quiet('Log.enable'), quiet('Network.enable'),
      quiet('Emulation.setFocusEmulationEnabled', { enabled: true }),
      quiet('Target.setAutoAttach', { autoAttach: true, waitForDebuggerOnStart: true, flatten: true, filter: [{ type: 'service_worker', exclude: true }, {}] }),
      this.options.phone && quiet('Emulation.setTouchEmulationEnabled', { enabled: true, maxTouchPoints: 5 })]);
    await resume();
  }

  #event({ method, params, sessionId }) {
    const session = this.sessions.get(sessionId);
    if (!session) return;
    const at = session.url ? ` [${session.url.replace(/\/t\/[^/]+/, '/t/…')}]` : '';
    if (method === 'Target.attachedToTarget') {
      const info = params.targetInfo;
      this.#prepare({ id: params.sessionId, target: info.targetId, type: info.type, url: info.url, parent: sessionId });
    } else if (method === 'Target.detachedFromTarget') {
      this.sessions.delete(params.sessionId);
    } else if (method === 'Runtime.exceptionThrown') {
      const e = params.exceptionDetails;
      this.errors.push(`${e.exception?.description ?? e.text}${at}`);
    } else if (method === 'Runtime.consoleAPICalled') {
      this.console.push(`${params.type}: ${params.args.map((a) => a.value ?? a.description).join(' ')}${at}`);
    } else if (method === 'Log.entryAdded') {
      const e = params.entry, line = `${e.level}: ${e.text} ${e.url ?? ''}${at}`;
      this.console.push(line);
      if (/Content Security Policy/.test(e.text)) this.errors.push(line);
    } else if (method === 'Page.javascriptDialogOpening') {
      this.dialogs.push(params.message);
      const accept = params.type === 'beforeunload' || this.answer !== false;
      this.browser.send('Page.handleJavaScriptDialog', { accept, promptText: typeof this.answer === 'string' ? this.answer : undefined }, sessionId).catch(() => {});
    }
  }

  async owner(parent, kid) {
    const { backendNodeId: node } = await this.send('DOM.getFrameOwner', { frameId: kid.target }, parent.id);
    const [{ node: el }, { model }] = await Promise.all([this.send('DOM.describeNode', { backendNodeId: node }, parent.id), this.send('DOM.getBoxModel', { backendNodeId: node }, parent.id)]);
    const at = el.attributes.indexOf('title');
    return { node, title: at < 0 ? '' : el.attributes[at + 1], x: model.content[0], y: model.content[1], scale: (model.content[2] - model.content[0]) / model.width };
  }

  async inside(session) {
    const { frameTree } = await this.send('Page.getFrameTree', {}, session.id);
    const find = (node) => node.frame.id === session.target ? node : (node.childFrames ?? []).map(find).find(Boolean);
    return (find(frameTree)?.childFrames ?? []).map((c) => c.frame.id);
  }

  async offline(cut = true) {
    await this.send(...cutOff(cut));
    const { targetInfos } = await this.browser.send('Target.getTargets', { filter: [{ type: 'service_worker' }] });
    for (const worker of targetInfos.filter((i) => i.browserContextId === this.context)) {
      this.workers[worker.targetId] ??= (await this.browser.send('Target.attachToTarget', { targetId: worker.targetId, flatten: true })).sessionId;
      await this.send('Network.enable', {}, this.workers[worker.targetId]);
      await this.send(...cutOff(cut), this.workers[worker.targetId]);
    }
  }

  async goto(path) {
    const url = new URL(path, this.options.origin).href;
    const { errorText } = await this.send('Page.navigate', { url });
    if (errorText) throw new Error(`${url}: ${errorText}`);
    await this.loaded();
  }

  loaded() {
    return this.until('the page never finishes loading', () => this.eval(() => document.readyState === 'complete' && location.href !== 'about:blank'));
  }

  async reload() {
    await this.eval(() => { window.stale = true; });
    await this.send('Page.reload');
    await this.until('the page never reloads', () => this.eval(() => !window.stale && document.readyState === 'complete'));
  }

  async seeAfterReload(want) {
    await this.until(`does not see ${told(want)} after reloading`, async () => {
      await this.reload();
      return (await this.text()).includes(want);
    });
  }

  async at(path) {
    await this.until(`never arrives at ${path}`, async () => {
      const now = await this.eval(() => location.pathname + location.search);
      if (path instanceof RegExp ? path.test(now) : now === path) return true;
      throw new Error(`it is at ${now}`);
    });
    return this.eval(() => location.pathname);
  }

  async moveTo([x, y], held = false, modifiers = 0) {
    this.#mouse = [x, y];
    await this.send('Input.dispatchMouseEvent', { type: 'mouseMoved', x, y, button: held ? 'left' : 'none', buttons: held ? 1 : 0, modifiers });
  }

  async clickAt([x, y], { times = 1, button = 'left', shift = false } = {}) {
    if (this.options.phone) {
      await this.send('Input.synthesizeTapGesture', { x, y, gestureSourceType: 'touch' });
      return;
    }
    const modifiers = shift ? MODIFIERS.Shift : 0;
    await this.moveTo([x, y]);
    for (let clickCount = 1; clickCount <= times; clickCount++) {
      const press = { x, y, button, clickCount, modifiers };
      await this.send('Input.dispatchMouseEvent', { type: 'mousePressed', buttons: button === 'right' ? 2 : 1, ...press });
      await this.send('Input.dispatchMouseEvent', { type: 'mouseReleased', ...press });
    }
  }

  async drag([x0, y0], [x1, y1], { steps = 8, before } = {}) {
    await this.moveTo([x0, y0]);
    await this.send('Input.dispatchMouseEvent', { type: 'mousePressed', x: x0, y: y0, button: 'left', buttons: 1, clickCount: 1 });
    for (let i = 1; i <= steps; i++) {
      await this.moveTo([x0 + (x1 - x0) * i / steps, y0 + (y1 - y0) * i / steps], true);
      await sleep(16);
    }
    await before?.();
    await this.send('Input.dispatchMouseEvent', { type: 'mouseReleased', x: x1, y: y1, button: 'left', buttons: 0, clickCount: 1 });
  }

  async press(chord) {
    const parts = chord.split('+'), key = parts.pop();
    const modifiers = parts.reduce((sum, m) => sum + MODIFIERS[m], 0);
    const [code, name, text] = KEYS[key] ?? [key.toUpperCase().charCodeAt(0), /\d/.test(key) ? `Digit${key}` : `Key${key.toUpperCase()}`, key];
    const event = { key: key === 'Space' ? ' ' : key, code: name, windowsVirtualKeyCode: code, modifiers };
    const plain = !(modifiers & ~MODIFIERS.Shift) && text;
    await this.send('Input.dispatchKeyEvent', { type: plain ? 'keyDown' : 'rawKeyDown', ...event, ...(plain && { text }) });
    await this.send('Input.dispatchKeyEvent', { type: 'keyUp', ...event });
  }

  async command(name) {
    const event = { key: 'a', code: 'KeyA', windowsVirtualKeyCode: 65, modifiers: process.platform === 'darwin' ? MODIFIERS.Meta : MODIFIERS.Control };
    await this.send('Input.dispatchKeyEvent', { type: 'rawKeyDown', ...event, commands: [name] });
    await this.send('Input.dispatchKeyEvent', { type: 'keyUp', ...event });
  }

  async type(text) {
    for (const char of text) {
      if (char === '\n') await this.press('Enter');
      else if (/[ -~]/.test(char)) {
        const event = { key: char, windowsVirtualKeyCode: /[a-z0-9 ]/i.test(char) ? char.toUpperCase().charCodeAt(0) : 0 };
        await this.send('Input.dispatchKeyEvent', { type: 'keyDown', text: char, ...event });
        await this.send('Input.dispatchKeyEvent', { type: 'keyUp', ...event });
      } else await this.send('Input.insertText', { text: char });
    }
  }

  async download(start) {
    const dir = join(this.browser.dir, `dl-${this.context}`);
    mkdirSync(dir, { recursive: true });
    await this.browser.send('Browser.setDownloadBehavior', { behavior: 'allowAndName', browserContextId: this.context, downloadPath: dir, eventsEnabled: true });
    let begun, finished;
    const watch = ({ method, params }) => {
      if (method === 'Browser.downloadWillBegin') begun = params;
      if (method === 'Browser.downloadProgress' && params.state === 'completed') finished = params;
    };
    this.browser.handlers.add(watch);
    try {
      await start();
      await this.until('no file is downloaded', () => begun && finished?.guid === begun.guid);
      return { name: begun.suggestedFilename, data: readFileSync(join(dir, begun.guid)) };
    } finally {
      this.browser.handlers.delete(watch);
    }
  }

  async shot(file) {
    const { data } = await this.send('Page.captureScreenshot', { format: 'png' });
    writeFileSync(file, Buffer.from(data, 'base64'));
    return file;
  }

  async close() {
    this.browser.handlers.delete(this.listener);
    await this.browser.send('Target.disposeBrowserContext', { browserContextId: this.context }).catch(() => {});
  }
}

export async function launch(dir) {
  const profile = join(dir, 'chrome');
  mkdirSync(profile, { recursive: true });
  const args = ['--headless=new', '--remote-debugging-port=0', `--user-data-dir=${profile}`, '--no-first-run', '--no-default-browser-check',
    '--disable-extensions', '--disable-background-networking', '--disable-component-update', '--disable-sync', '--mute-audio', '--site-per-process', '--password-store=basic', '--use-mock-keychain',
    '--disable-features=Translate,PasswordManagerOnboarding', '--window-size=1280,800', ...(process.env.E2E_CHROME_ARGS?.split(' ') ?? []), 'about:blank'];
  const proc = spawn(findChrome(), args, { stdio: ['ignore', 'ignore', 'pipe'] });
  let log = '';
  const url = await new Promise((ok, no) => {
    const timer = setTimeout(() => no(new Error(`Chrome did not start: ${log}`)), 30000);
    proc.stderr.on('data', (chunk) => {
      log += chunk;
      const found = /DevTools listening on (ws:\S+)/.exec(log);
      if (found) { clearTimeout(timer); ok(found[1]); }
    });
    proc.on('exit', (code) => no(new Error(`Chrome stopped with ${code}: ${log}`)));
  }).catch((err) => { proc.kill('SIGKILL'); throw err; });
  const browser = await Connection.open(url);
  browser.dir = dir;
  browser.proc = proc;
  browser.userAgent = (await browser.send('Browser.getVersion')).userAgent;
  browser.open = async (who, options) => {
    const { browserContextId } = await browser.send('Target.createBrowserContext', { disposeOnDetach: true });
    if (options.session) {
      await browser.send('Storage.setCookies', { browserContextId, cookies: [{ name: '__Host-tp_session', value: options.session, url: `${options.origin}/`, path: '/', secure: true, httpOnly: true, sameSite: 'Lax' }] });
    }
    const { targetId } = await browser.send('Target.createTarget', { url: 'about:blank', browserContextId, newWindow: true });
    const page = new Page(browser, who, options);
    await page.start(targetId, browserContextId);
    return page;
  };
  return browser;
}
