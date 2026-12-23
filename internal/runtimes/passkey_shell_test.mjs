import { test } from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import { readFileSync } from 'node:fs';

const SRC = readFileSync(new URL('../web/static/passkey.js', import.meta.url), 'utf8');
const b64 = (bytes) => Buffer.from(bytes).toString('base64url');
const RAW = Uint8Array.from([251, 255, 190, 0, 1, 2, 3]);

function page({ kind = 'login', supported = true, reply = {}, ask } = {}) {
  const on = {}, win = {}, asked = [], fetched = [], went = [];
  const button = { disabled: false }, problem = { hidden: true, textContent: '' };
  const form = {
    hidden: true, submitted: 0, dataset: { passkeyBegin: `/${kind}/begin` }, elements: { credential: { value: '' } },
    querySelector: (s) => (s === 'button' ? button : problem),
    addEventListener: (type, fn) => { on[type] = fn; },
    submit() { this.submitted++; },
  };
  const unsupported = { hidden: true };
  const credentials = { get: async (o) => { asked.push(o.publicKey); return ask(); }, create: async (o) => { asked.push(o.publicKey); return ask(); } };
  const window = {
    PublicKeyCredential: supported ? class {} : undefined, location: { pathname: '/settings/passkeys', assign: (u) => went.push(u) },
    addEventListener: (type, fn) => { win[type] = fn; },
  };
  vm.runInContext(SRC, vm.createContext({
    window, navigator: { credentials }, atob, btoa, URLSearchParams: class { constructor(f) { this.f = f; } }, FormData: class { constructor(f) { this.f = f; } },
    fetch: async (url, init) => { fetched.push({ url, ...init }); return { ok: true, status: 200, json: async () => ({ publicKey: reply.publicKey }), text: async () => reply.text, ...reply }; },
    document: { querySelectorAll: (s) => (s === `[data-passkey-${kind}]` ? [form] : s === '[data-passkey-unsupported]' ? [unsupported] : []) },
  }));
  return { form, button, problem, unsupported, asked, fetched, went, win, submit: () => on.submit({ preventDefault() {} }) };
}

const refuse = (name) => () => { throw Object.assign(new Error(name), { name }); };

test('passkey.js: signs in with base64url both ways and leaves extensions out', async () => {
  const s = page({
    reply: { publicKey: { challenge: b64(RAW), rpId: 'app.example.test' } },
    ask: () => ({ id: b64(RAW), rawId: RAW.buffer, type: 'public-key', getClientExtensionResults: () => ({ credProps: {} }),
      response: { clientDataJSON: RAW.buffer, authenticatorData: RAW.buffer, signature: RAW.buffer, userHandle: RAW.buffer } }),
  });
  assert.equal(s.form.hidden, false);
  assert.equal(s.unsupported.hidden, true);
  await s.submit();
  assert.deepEqual([...s.asked[0].challenge], [...RAW]);
  assert.equal(s.fetched[0].url, '/login/begin');
  assert.equal(s.fetched[0].method, 'POST');
  const t = b64(RAW);
  assert.deepEqual(JSON.parse(s.form.elements.credential.value), { id: t, rawId: t, type: 'public-key',
    response: { clientDataJSON: t, authenticatorData: t, signature: t, userHandle: t } });
  assert.equal(s.form.submitted, 1);
  assert.equal(s.button.disabled, true);
});

test('passkey.js: adds a passkey and skips those already on the device', async () => {
  const s = page({
    kind: 'add', reply: { publicKey: { challenge: b64(RAW), user: { id: b64(RAW) }, excludeCredentials: [{ id: b64(RAW), type: 'public-key' }] } },
    ask: () => ({ id: b64(RAW), rawId: RAW.buffer, type: 'public-key',
      response: { clientDataJSON: RAW.buffer, attestationObject: RAW.buffer, getTransports: () => ['internal'] } }),
  });
  await s.submit();
  assert.deepEqual([...s.asked[0].user.id], [...RAW]);
  assert.deepEqual([...s.asked[0].excludeCredentials[0].id], [...RAW]);
  assert.deepEqual(JSON.parse(s.form.elements.credential.value).response, { attestationObject: b64(RAW), transports: ['internal'], clientDataJSON: b64(RAW) });
});

test('passkey.js: explains a refusal and can try again', async () => {
  for (const [name, text] of [['NotAllowedError', /Đã huỷ/], ['InvalidStateError', /đã có passkey/], ['SecurityError', /Không dùng được/]]) {
    const s = page({ reply: { publicKey: { challenge: b64(RAW) } }, ask: refuse(name) });
    await s.submit();
    assert.match(s.problem.textContent, text);
    assert.equal(s.problem.hidden, false);
    assert.equal(s.button.disabled, false);
    assert.equal(s.form.submitted, 0);
  }
  const s = page({ reply: { ok: false, status: 429, text: async () => 'Thử quá nhiều lần.\n' } });
  await s.submit();
  assert.equal(s.problem.textContent, 'Thử quá nhiều lần.');
  assert.equal(s.asked.length, 0);
});

test('passkey.js: an ended session goes to sign-in, and going back clears the old answer', async () => {
  const s = page({ kind: 'add', reply: { ok: false, status: 401, text: async () => 'unauthorized' } });
  await s.submit();
  assert.deepEqual(s.went, ['/login?next=%2Fsettings%2Fpasskeys']);
  s.form.elements.credential.value = 'old';
  s.button.disabled = true;
  s.win.pageshow({ persisted: true });
  assert.equal(s.form.elements.credential.value, '');
  assert.equal(s.button.disabled, false);
});

test('passkey.js: stays hidden where the browser has no passkeys', () => {
  const s = page({ supported: false });
  assert.equal(s.form.hidden, true);
  assert.equal(s.unsupported.hidden, false);
});
