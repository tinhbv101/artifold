import { test } from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import { readFileSync } from 'node:fs';

const APP_AI = readFileSync(new URL('../web/static/ai.js', import.meta.url), 'utf8');
const BRIDGE = readFileSync(new URL('./files/ai-bridge@1.js', import.meta.url), 'utf8');
const plain = (v) => JSON.parse(JSON.stringify(v));

function appAI() {
  const window = {};
  vm.runInContext(APP_AI, vm.createContext({ window, TextDecoder, JSON, Error, Promise }));
  return window.TPAI;
}

function fakeFetch(status, chunks) {
  const calls = [];
  const enc = new TextEncoder();
  const fn = async (url, init) => {
    calls.push({ url, init });
    let i = 0;
    return {
      ok: status === 200,
      text: async () => chunks.join(''),
      body: { getReader: () => ({ read: async () => (i < chunks.length ? { value: enc.encode(chunks[i++]), done: false } : { done: true }) }) },
    };
  };
  return { fn, calls };
}

test('ai.js: run streams NDJSON split across chunks and sends csrf', async () => {
  const A = appAI();
  const f = fakeFetch(200, ['{"t":"Xin "}\n{"t":"ch', 'ào"}\n', '{"done":true}\n']);
  const seen = [];
  const text = await A.run('/a/p/ai', { task: 'summary' }, (t) => seen.push(t), { fetch: f.fn, token: 'tok' });
  assert.equal(text, 'Xin chào');
  assert.deepEqual(seen, ['Xin ', 'Xin chào']);
  assert.equal(f.calls[0].init.headers['X-CSRF-Token'], 'tok');
  assert.equal(f.calls[0].init.method, 'POST');
  assert.deepEqual(JSON.parse(f.calls[0].init.body), { task: 'summary' });
});

test('ai.js: run surfaces server and stream errors', async () => {
  const A = appAI();
  await assert.rejects(A.run('/x', {}, null, { fetch: fakeFetch(409, ['Bạn chưa thêm khoá AI.']).fn }), /chưa thêm khoá/);
  await assert.rejects(A.run('/x', {}, null, { fetch: fakeFetch(200, ['{"t":"a"}\n{"error":"Hết hạn mức"}\n']).fn }), /Hết hạn mức/);
  await assert.rejects(A.run('/x', {}, null, { fetch: fakeFetch(200, ['{"t":"a"}\n']).fn }), /bị ngắt/);
});

test('ai.js: frame requests are validated', () => {
  const A = appAI();
  const ok = { k: 'ai-open', rid: 'r1', task: 'board', input: 'quy trình' };
  assert.equal(A.validFrameRequest(ok), true);
  assert.equal(A.validFrameRequest({ ...ok, task: 'ask', input: '@ai vì sao?' }), true);
  assert.equal(A.validFrameRequest({ ...ok, task: 'cluster', input: '1. Chậm\n2. Lỗi' }), true);
  assert.equal(A.validFrameRequest({ ...ok, k: 'ai' }), false);
  assert.equal(A.validFrameRequest({ ...ok, task: 'summary' }), false);
  assert.equal(A.validFrameRequest({ ...ok, input: '' }), false);
  assert.equal(A.validFrameRequest({ ...ok, input: 'x'.repeat(20001) }), false);
  assert.equal(A.validFrameRequest({ ...ok, rid: 'bad id' }), false);
  assert.equal(A.validFrameRequest({ ...ok, lang: 'x'.repeat(41) }), false);
});

function shellBridge({ trusted = true } = {}) {
  const A = appAI();
  const posted = [], runs = [], replies = [], asked = [];
  let answer = null;
  const frame = { contentWindow: { postMessage: (m) => posted.push(plain(m)) } };
  const b = A.bridge(frame, '/a/p/ai', {
    trusted: () => trusted,
    status: async () => true,
    confirm: (req) => { asked.push(plain(req)); return new Promise((r) => { answer = r; }); },
    run: async (url, task, onText) => { runs.push({ url, task }); onText('gra'); return 'graph TD'; },
    reply: async (url) => { replies.push(url); },
  });
  const send = async (data, source = frame.contentWindow) => { b.onMessage({ source, data }); await new Promise((r) => setTimeout(r, 0)); };
  return { b, frame, posted, runs, replies, asked, send, click: async (yes) => { answer(yes); await new Promise((r) => setTimeout(r, 0)); } };
}

test('ai.js: a frame message only opens the panel; the request runs after a click in the app shell', async () => {
  const s = shellBridge();
  await s.send({ k: 'ai-open', rid: 'r1', task: 'board', input: 'x' }, {});
  assert.equal(s.asked.length, 0, 'another window');
  await s.send({ k: 'ai', rid: 'r1', task: 'board', input: 'x' });
  assert.equal(s.asked.length, 0, 'the old direct request is gone');
  await s.send({ k: 'ai-open', rid: 'r1', task: 'board', input: 'x' });
  assert.deepEqual(s.asked, [{ task: 'board', input: 'x', lang: '' }]);
  assert.equal(s.runs.length, 0, 'nothing runs before the click');
  await s.click(true);
  assert.deepEqual(plain(s.runs), [{ url: '/a/p/ai', task: { task: 'board', input: 'x', lang: '' } }]);
  assert.deepEqual(s.posted.map((m) => m.k), ['ai-chunk', 'ai-done']);
  assert.equal(s.posted[1].text, 'graph TD');
});

test('ai.js: cancelling the panel runs nothing; @ai thread replies go to the reply endpoint', async () => {
  const s = shellBridge();
  await s.send({ k: 'ai-open', rid: 'r1', task: 'rewrite', input: 'đoạn' });
  await s.click(false);
  assert.equal(s.runs.length, 0);
  assert.equal(s.posted[0].k, 'ai-error');
  await s.send({ k: 'ai-open', rid: 'r2', task: 'ask', input: '@ai vì sao?' });
  await s.click(true);
  assert.equal(s.runs.length, 0);
  assert.deepEqual(s.replies, ['/a/p/ai/reply']);
  assert.equal(s.posted.at(-1).k, 'ai-done');
});

test('ai.js: an untrusted frame cannot even open the panel', async () => {
  const s = shellBridge({ trusted: false });
  await s.send({ k: 'ai-hello' });
  await s.send({ k: 'ai-open', rid: 'r1', task: 'board', input: 'x' });
  assert.equal(s.asked.length + s.runs.length + s.posted.length, 0);
});

function bridgeEnv() {
  const listeners = [];
  const sent = [];
  const parent = { postMessage: (m) => sent.push(m) };
  const window = {};
  const ctx = vm.createContext({ window, parent, self: {}, addEventListener: (t, fn) => listeners.push(fn), Promise, Error, Map, Set, String });
  vm.runInContext(BRIDGE, ctx);
  const deliver = (data, source = parent) => listeners.forEach((fn) => fn({ source, data }));
  return { B: window.AIBridge, sent, deliver, parent };
}

test('ai-bridge: says hello, tracks readiness from the parent only', () => {
  const { B, sent, deliver } = bridgeEnv();
  assert.deepEqual(plain(sent), [{ k: 'ai-hello' }]);
  const seen = [];
  B.onChange((on) => seen.push(on));
  deliver({ k: 'ai-ready', on: true }, {});
  assert.equal(B.on, false);
  deliver({ k: 'ai-ready', on: true });
  assert.equal(B.on, true);
  assert.deepEqual(seen, [false, true]);
});

test('ai-bridge: ask resolves with streamed text and rejects on error', async () => {
  const { B, sent, deliver } = bridgeEnv();
  const chunks = [];
  const p = B.ask('rewrite', 'đoạn', { onText: (t) => chunks.push(t) });
  const req = sent[1];
  assert.equal(req.k, 'ai-open');
  assert.equal(req.task, 'rewrite');
  deliver({ k: 'ai-chunk', rid: req.rid, text: 'Đo' });
  deliver({ k: 'ai-done', rid: req.rid, text: 'Đoạn mới' });
  assert.equal(await p, 'Đoạn mới');
  assert.deepEqual(chunks, ['Đo']);
  const q = B.ask('formula', 'tổng');
  deliver({ k: 'ai-error', rid: sent[2].rid, message: 'Hết hạn mức' });
  await assert.rejects(q, /Hết hạn mức/);
});

test('ai-bridge: thread asks the app shell only for an @ai comment while AI is on', () => {
  const { B, sent, deliver } = bridgeEnv();
  B.thread('@ai vì sao?');
  assert.equal(sent.length, 1, 'off: nothing asked');
  deliver({ k: 'ai-ready', on: true });
  B.thread('bình thường');
  B.thread('@ai vì sao?');
  assert.equal(sent.length, 2);
  assert.deepEqual({ k: sent[1].k, task: sent[1].task, input: sent[1].input }, { k: 'ai-open', task: 'ask', input: '@ai vì sao?' });
});

test('ai-bridge: isAsk and stripFence', () => {
  const { B } = bridgeEnv();
  assert.equal(B.isAsk('@ai tóm tắt'), true);
  assert.equal(B.isAsk('  @AI\nvì sao'), true);
  assert.equal(B.isAsk('@ai'), false);
  assert.equal(B.isAsk('hỏi @ai x'), false);
  assert.equal(B.stripFence('```mermaid\nflowchart TD\nA-->B\n```'), 'flowchart TD\nA-->B');
  assert.equal(B.stripFence('```\n=SUM(B2:B9)\n```'), '=SUM(B2:B9)');
  assert.equal(B.stripFence(' =SUM(A1) '), '=SUM(A1)');
});

const { bootBoard, hello, walk, moduleSrc, VIEWER } = await import('./testdata/whiteboard.mjs');

function aiBoard(bridge, me) {
  const env = bootBoard([moduleSrc('diagram-parse'), moduleSrc('mermaid'), 'window.Whiteboard.register((api) => { window.api = api; });']);
  hello(env, {}, me);
  env.api = env.window.api;
  env.api.setView({ x: 0, y: 0, z: 1 });
  env.window.AIBridge = bridge;
  return env;
}
const byLabelIn = (env, label) => { let b = null; walk(env.root, (n) => { if (!b && n.attrs?.['aria-label'] === label) b = n; }); return b; };
const toastsIn = (env) => { const out = []; walk(env.root, (n) => { if (n.cls?.has('wb-toast') && n.textContent) out.push(n.textContent); }); return out; };
const settle = () => new Promise((r) => setTimeout(r, 0));

test('board AI: Vẽ bằng AI sends the description and imports the Mermaid reply as one undo step', async () => {
  const asks = [];
  const env = aiBoard({ on: true, ask: async (task, input) => { asks.push([task, input]); return '```mermaid\nflowchart TD\nA[Nhận đơn] --> B[Duyệt]\n```'; } });
  byLabelIn(env, 'Vẽ bằng AI').fire('click');
  const dlg = env.find('wb-mm-dialog');
  assert.ok(!dlg.hidden);
  env.find('wb-mm-text').value = 'quy trình duyệt đơn';
  byLabelIn(env, 'Vẽ sơ đồ bằng AI từ mô tả').fire('click');
  await settle();
  assert.deepEqual(asks, [['board', 'quy trình duyệt đơn']]);
  const types = Object.values(plain(env.board.state.elements)).map((e) => e.type).sort();
  assert.deepEqual(types, ['arrow', 'shape', 'shape']);
  assert.equal(dlg.hidden, true);
  env.api.undo();
  assert.deepEqual(plain(env.board.state.elements || {}), {});
});

test('board AI: a non-Mermaid reply or an error toasts and changes nothing', async () => {
  let reply = 'Xin lỗi, tôi không vẽ được.';
  const env = aiBoard({ on: true, ask: async () => { if (reply instanceof Error) throw reply; return reply; } });
  byLabelIn(env, 'Vẽ bằng AI').fire('click');
  env.find('wb-mm-text').value = 'sơ đồ';
  byLabelIn(env, 'Vẽ sơ đồ bằng AI từ mô tả').fire('click');
  await settle();
  assert.ok(toastsIn(env).some((t) => t.includes('Mermaid')));
  reply = new Error('Khoá API không hợp lệ');
  byLabelIn(env, 'Vẽ sơ đồ bằng AI từ mô tả').fire('click');
  await settle();
  assert.deepEqual(plain(env.board.state.elements || {}), {});
  assert.ok(toastsIn(env).some((t) => t.includes('Khoá API không hợp lệ')));
});

test('board AI: without a key the button explains how to add one and asks nothing', async () => {
  let asked = false;
  const env = aiBoard({ on: false, NO_KEY: 'Bạn chưa thêm khoá AI', ask: async () => { asked = true; return ''; } });
  byLabelIn(env, 'Vẽ bằng AI').fire('click');
  env.find('wb-mm-text').value = 'sơ đồ';
  byLabelIn(env, 'Vẽ sơ đồ bằng AI từ mô tả').fire('click');
  await settle();
  assert.equal(asked, false);
  assert.ok(toastsIn(env).some((t) => t.includes('khoá AI')));
});

function docKit() {
  const window = {};
  const ctx = vm.createContext({ window, document: { readyState: 'loading', addEventListener() {} } });
  for (const f of ['live@1.js', 'sheet-engine@1.js', 'doc-edit@1.js']) vm.runInContext(readFileSync(new URL('./files/' + f, import.meta.url), 'utf8'), ctx);
  const D = window.DocEdit, E = window.SheetEngine, L = window.Live;
  const keys = { keyBetween: E.keyBetween, rekey: E.rekey };
  const state = (spec) => {
    const st = { blocks: {} }, ks = E.rekey(spec.length);
    spec.forEach(([id, type, text], k) => { st.blocks[id] = { at: ks[k], type, ...(text ? { runs: [{ t: text }] } : {}) }; });
    return st;
  };
  let n = 0;
  const newId = () => 'n' + (++n);
  const texts = (st) => plain(D.ordered(st).map((b) => [b.type, D.runsText(b.runs)]));
  return { D, L, keys, state, newId, texts };
}

test('doc AI: aiInput joins the selected text blocks in order and skips others', () => {
  const { D, state } = docKit();
  const bs = D.ordered(state([['a', 'paragraph', 'Một'], ['t', 'divider'], ['b', 'bullet', 'Hai'], ['c', 'paragraph', 'Ba']]));
  assert.equal(D.aiInput(bs, ['b', 'a', 't']), 'Một\n\nHai');
  assert.equal(D.aiInput(bs, ['zz']), '');
});

test('doc AI: rewrite replaces the first selected block, drops the others and adds extra paragraphs after it', () => {
  const { D, L, keys, state, newId, texts } = docKit();
  const st = state([['a', 'paragraph', 'Một'], ['b', 'paragraph', 'Hai'], ['c', 'paragraph', 'Ba']]);
  const ops = D.aiOps(D.ordered(st), ['a', 'b'], 'rewrite', 'Mới một\n\nMới hai\nMới ba', newId, keys);
  assert.deepEqual(texts(L.applyOps(st, ops).state), [['paragraph', 'Mới một'], ['paragraph', 'Mới hai'], ['paragraph', 'Mới ba'], ['paragraph', 'Ba']]);
});

test('doc AI: rewrite keeps a heading or list type on the first block', () => {
  const { D, L, keys, state, newId, texts } = docKit();
  const st = state([['h', 'heading', 'Cũ'], ['x', 'bullet', 'Ý']]);
  const out = L.applyOps(st, D.aiOps(D.ordered(st), ['x'], 'shorten', 'Ý ngắn\nÝ hai', newId, keys)).state;
  assert.deepEqual(texts(out), [['heading', 'Cũ'], ['bullet', 'Ý ngắn'], ['bullet', 'Ý hai']]);
});

test('doc AI: continue inserts new paragraphs after the last selected block', () => {
  const { D, L, keys, state, newId, texts } = docKit();
  const st = state([['a', 'paragraph', 'Một'], ['b', 'paragraph', 'Hai'], ['c', 'paragraph', 'Ba']]);
  const out = L.applyOps(st, D.aiOps(D.ordered(st), ['a', 'b'], 'continue', 'Tiếp một\n\nTiếp hai', newId, keys)).state;
  assert.deepEqual(texts(out), [['paragraph', 'Một'], ['paragraph', 'Hai'], ['paragraph', 'Tiếp một'], ['paragraph', 'Tiếp hai'], ['paragraph', 'Ba']]);
});

test('doc AI: empty text or vanished blocks give no ops', () => {
  const { D, keys, state, newId } = docKit();
  const bs = D.ordered(state([['a', 'paragraph', 'Một']]));
  assert.deepEqual(plain(D.aiOps(bs, ['a'], 'rewrite', '  \n ', newId, keys)), []);
  assert.deepEqual(plain(D.aiOps(bs, ['gone'], 'rewrite', 'x', newId, keys)), []);
});

function sheetKit() {
  const window = {};
  const ctx = vm.createContext({ window, document: { readyState: 'loading', addEventListener() {} } });
  for (const f of ['live@1.js', 'sheet-engine@1.js', 'sheet-edit@1.js', 'sheet-extras@1.js', 'sheet@1.js']) vm.runInContext(readFileSync(new URL('./files/' + f, import.meta.url), 'utf8'), ctx);
  const E = window.SheetEngine, L = window.Live, XT = window.SheetExtras;
  const st = { meta: { sheet: { v: 1, title: '', tabs: ['t1'] } }, tabs: { t1: { name: 'S' } }, rows: {}, cols: {} };
  E.nKeysBetween('', '', 5).forEach((at, i) => { st.rows[`r${i + 1}`] = { tab: 't1', at }; });
  E.nKeysBetween('', '', 3).forEach((at, i) => { st.cols[`c${i + 1}`] = { tab: 't1', at }; });
  [['Tên', 'Doanh thu'], ['A', 10], ['B', 20]].forEach((row, i) => row.forEach((v, j) => { st.rows[`r${i + 1}`][`c${j + 1}`] = { in: v }; }));
  let n = 0;
  const sctx = { state: st, grid: E.loadGrid(st), id: () => 'n:' + ++n };
  return { E, L, XT, st, sctx };
}

test('sheet AI: a fenced formula reply is validated and written to the target cell', () => {
  const { E, L, XT, st, sctx } = sheetKit();
  const r = XT.aiFormulaOps(sctx, 't1', 3, 1, 'Đây là công thức:\n```\n=SUM(B2:B3)\n```');
  assert.equal(r.formula, '=SUM(B2:B3)');
  const out = L.applyOps(st, r.ops).state;
  assert.deepEqual(plain(new E.Recalc(out).values.get(E.cellKey('t1', 'r4', 'c2'))), { k: 'num', v: 30 });
});

test('sheet AI: replies that are not a usable formula are refused with a reason', () => {
  const { XT, sctx } = sheetKit();
  assert.throws(() => XT.aiFormulaOps(sctx, 't1', 3, 1, 'Tôi không biết.'), /không trả về công thức/);
  assert.throws(() => XT.aiFormulaOps(sctx, 't1', 3, 1, '=SUM('), /không hợp lệ/);
  assert.throws(() => XT.aiFormulaOps(sctx, 't1', 3, 1, '=NOPE(B2)'), /chưa hỗ trợ/);
});

test('sheet AI: the prompt names the target cell and the header row', () => {
  const { XT, sctx } = sheetKit();
  const p = XT.aiFormulaPrompt(sctx.grid, 't1', 3, 1, (ci) => ['Tên', 'Doanh thu', ''][ci], 'tổng doanh thu');
  assert.match(p, /B4/);
  assert.match(p, /A: Tên/);
  assert.match(p, /B: Doanh thu/);
  assert.match(p, /tổng doanh thu/);
});

test('board comments: "@ai" without a key posts the comment and shows a private hint; with a key no hint', async () => {
  const { drag } = await import('./testdata/whiteboard.mjs');
  for (const on of [false, true]) {
    const env = bootBoard([moduleSrc('comments')]);
    env.streams.at(-1).emit('hello', { seq: 1, me: { id: 1, name: 'An', canEdit: true, client: 'c1' }, liveToken: 'tok', snapshot: [] });
    env.window.AIBridge = { on, NO_KEY: 'Bạn chưa thêm khoá AI', isAsk: (t) => /^\s*@ai\s+\S/i.test(t) };
    Object.assign(env.board.view, { x: 0, y: 0, z: 1 });
    env.board.setTool('comment');
    drag(env, [120, 90], [120, 90]);
    let ta = null;
    walk(env.root, (n) => { if (!ta && n.cls?.has('wb-cinput')) ta = n; });
    ta.value = '@ai tóm tắt bảng';
    walk(env.root, (n) => { if (n.tagName === 'BUTTON' && n.attrs?.['aria-label'] === 'Gửi') n.fire('click', { preventDefault() {}, stopPropagation() {} }); });
    assert.equal(Object.keys(env.board.state.comments || {}).length, 1);
    assert.equal(toastsIn(env).some((t) => t.includes('khoá AI')), !on);
  }
});
