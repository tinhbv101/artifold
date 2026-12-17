import { test } from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import { moduleSrc } from './testdata/whiteboard.mjs';

function load() {
  const window = { Whiteboard: { register() {} } };
  const ctx = vm.createContext({ window, TextEncoder });
  for (const area of ['diagram-parse', 'mermaid', 'export']) vm.runInContext(moduleSrc(area), ctx);
  return { M: window.__wbMermaid, X: window.__wbExport };
}
const { M, X } = load();
const plain = (v) => JSON.parse(JSON.stringify(v));

function boardOf(text) {
  const m = M.parse(text);
  assert.equal(m.error, undefined);
  const els = Object.fromEntries(M.build(m).items.map((i) => [i.key, i.el]));
  return els;
}
const boxOf = (els) => (id) => {
  const el = els[id];
  if (!el) return null;
  return { x: el.x, y: el.y, w: el.w, h: el.type === 'record' ? M.recordHeight(el) : el.h };
};
function roundTrip(text, ids = []) {
  const els = boardOf(text), out = X.mermaid(els, ids, boxOf(els));
  assert.equal(out.error, undefined, out.error);
  const again = M.parse(out.text);
  assert.equal(again.error, undefined, out.text);
  assert.equal(again.skipped, 0, out.text);
  assert.equal(M.parse(text).skipped, 0);
  return { before: M.parse(text), after: again, out, els };
}
const sorted = (a) => [...a].sort();

const FLOW = [
  'flowchart LR',
  'subgraph g1 [Nhóm xử lý]',
  '  c[Lưu]',
  '  f[/Nhập/]',
  '  subgraph inner [Bên trong]',
  '    h{{Chuẩn bị}}',
  '  end',
  'end',
  'a([Bắt đầu]) --> b{Hợp lệ?}',
  'b -->|Có| c',
  'b -.->|Không| d[(CSDL)]',
  'c ==> e((Kết))',
  'f --o c',
  'f --x h',
  'a <--> d',
  'e --- a',
  'i[[Con]] --> g1',
  'j>Cờ] --> k(Tròn)',
  'k --> l[\\Tay/]',
].join('\n');

test('export: flowchart round-trips nodes, kinds, edges, labels and subgraphs', () => {
  const { before, after, out } = roundTrip(FLOW);
  assert.equal(out.kind, 'flowchart');
  assert.match(out.text, /^flowchart LR\n/);
  const nodes = (m) => sorted(m.nodes.filter((n) => n.shaped).map((n) => `${n.text}|${n.kind}`));
  assert.deepEqual(nodes(after), nodes(before));
  const label = (m) => (id) => m.nodes.find((n) => n.id === id)?.text ?? m.groups.find((g) => g.id === id)?.title;
  const edges = (m) => sorted(m.edges.map((e) => [label(m)(e.from), label(m)(e.to), e.start, e.end, e.style, e.label].join('|')));
  assert.deepEqual(edges(after), edges(before));
  const groups = (m) => sorted(m.groups.map((g) => `${g.title}<${m.groups.find((p) => p.id === g.parent)?.title ?? ''}:${sorted(g.members.map(label(m))).join(',')}`));
  assert.deepEqual(groups(after), groups(before));
});

test('export: flowchart direction follows the dominant axis of the links', () => {
  assert.match(roundTrip('flowchart TD\na-->b\nb-->c').out.text, /^flowchart TD\n/);
  assert.match(roundTrip('flowchart LR\na-->b\nb-->c').out.text, /^flowchart LR\n/);
});

test('export: flowchart text is quoted and escaped, ids are safe and unique', () => {
  const els = {
    'c1:1': { type: 'shape', kind: 'rect', x: 0, y: 0, w: 100, h: 50, text: 'Nói "chào" | a;b\ndòng 2' },
    'c1:2': { type: 'sticky', x: 300, y: 0, w: 100, h: 50, text: 'end' },
    'c1:3': { type: 'arrow', from: 'c1:1', to: 'c1:2', label: 'x | "y"' },
    'c1:4': { type: 'arrow', from: [0, 0], to: 'c1:2' },
    'c1:5': { type: 'arrow', from: 'c1:2', to: 'c1:1', headStart: 'arrow', headEnd: 'none' },
  };
  const out = X.mermaid(els, [], boxOf(els));
  assert.equal(out.text, [
    'flowchart LR',
    '  n1["Nói #quot;chào#quot; | a;b<br/>dòng 2"]',
    '  n2["end"]',
    '  n1 -->|"x #124; #quot;y#quot;"| n2',
    '  n1 --> n2',
  ].join('\n') + '\n');
  const m = M.parse(out.text);
  assert.equal(m.skipped, 0);
  assert.equal(m.nodes.length, 2);
  assert.equal(m.nodes[0].text, 'Nói "chào" | a;b\ndòng 2');
  assert.equal(m.edges[0].label, 'x | "y"');
});

const SEQ = [
  'sequenceDiagram',
  'actor U as Người dùng',
  'participant S as Máy chủ',
  'participant D as CSDL',
  'U->>+S: Đăng nhập',
  'S->>D: Truy vấn',
  'Note right of D: Chỉ đọc',
  'Note over U,S: Phiên; hết hạn',
  'Note left of U: Bắt đầu',
  'alt có tài khoản',
  '  D-->>S: Bản ghi',
  'else không có',
  '  D--)S: Rỗng',
  'end',
  'loop mỗi phút',
  '  S->S: Dọn dẹp',
  'end',
  'activate D',
  'S-->>-U: Kết quả',
  'deactivate D',
  'opt lỗi',
  '  S-xU: Hủy',
  '  S--xU',
  '  U-)S: Bỏ qua',
  'end',
].join('\n');

test('export: sequence round-trips participants, messages, frames and activations', () => {
  const { before, after, out } = roundTrip(SEQ);
  assert.equal(out.kind, 'sequence');
  const parts = (m) => m.parts.map((p) => `${p.text}|${p.kind}`);
  assert.deepEqual(parts(after), parts(before));
  const name = (m) => (id) => m.parts.find((p) => p.id === id).text;
  const steps = (m) => m.steps.filter((s) => s.t !== 'activate' && s.t !== 'deactivate')
    .map((s) => (s.t === 'msg' ? [s.t, name(m)(s.from), name(m)(s.to), s.msg, s.head, s.label] : s.t === 'note' ? [s.t, s.pos, s.who.map(name(m)).join(','), s.text] : [s.t, s.text, s.label]).join('|'));
  assert.deepEqual(steps(after), steps(before));
  assert.equal(after.steps.filter((x) => x.t === 'note').length, 3);
  const acts = (m) => M.build(m).items.filter((i) => i.el.type === 'lifeline').map((i) => `${i.el.text}:${(i.el.activations || []).length}`);
  assert.deepEqual(acts(after), acts(before));
});

test('export: sequence escapes semicolons and newlines in messages', () => {
  const els = {
    a: { type: 'lifeline', x: 0, y: 0, w: 120, h: 300, text: 'A-1', kind: 'object' },
    b: { type: 'lifeline', x: 200, y: 0, w: 120, h: 300, text: 'B', kind: 'object' },
    m: { type: 'arrow', from: 'a', to: 'b', fromAt: [0.5, 0.5], toAt: [0.5, 0.5], msg: 'sync', label: 'x;y\nz' },
    n: { type: 'arrow', from: 'a', to: 'b', fromAt: [0.5, 0.3], toAt: [0.5, 0.3] },
  };
  const out = X.mermaid(els, [], boxOf(els));
  assert.equal(out.text, ['sequenceDiagram', '  participant P1 as A-1', '  participant P2 as B', '  P1->>P2:', '  P1->>P2: x#59;y<br/>z'].join('\n') + '\n');
  assert.equal(M.parse(out.text).steps.at(-1).label, 'x;y\nz');
});

const ER = [
  'erDiagram',
  'CUSTOMER ||--o{ ORDER : places',
  'ORDER ||--|{ LINE-ITEM : contains',
  'CUSTOMER {',
  '  string name',
  '  string id PK',
  '}',
  'ORDER {',
  '  int id PK',
  '  string customer_id FK',
  '}',
  'KH["Khách hàng"] {',
  '  string ma PK, FK',
  '}',
  'KH |o..|{ ORDER : ""',
].join('\n');

test('export: ER round-trips entities, key rows and crow relationships', () => {
  const { before, after, out } = roundTrip(ER);
  assert.equal(out.kind, 'er');
  const ents = (m) => sorted(m.ents.map((e) => `${e.title}:${e.rows.map((r) => `${r.text}/${r.key || ''}`).join(',')}`));
  assert.deepEqual(ents(after), ents(before));
  const title = (m) => (id) => m.ents.find((e) => e.id === id).title;
  const rels = (m) => sorted(m.rels.map((r) => [title(m)(r.from), title(m)(r.to), r.start, r.end, r.dashed, r.label].join('|')));
  assert.deepEqual(rels(after), rels(before));
  assert.match(out.text, /^ {2}E\d+\["Khách hàng"\] \{$/m);
  assert.match(out.text, /^ {2}LINE-ITEM$/m);
});

const CLASS = [
  'classDiagram',
  'class Animal {',
  '  <<abstract>>',
  '  +String name',
  '  +move() void',
  '}',
  'class List~T~ {',
  '  +add(T x)',
  '}',
  'Animal <|-- Dog',
  'Dog *-- Leg : có',
  'Dog o-- Owner',
  'Dog ..> Food : ăn',
  'Dog --> Owner',
  'List <.. Dog',
].join('\n');

test('export: class diagram round-trips classes, members, stereotypes and UML relations', () => {
  const { before, after, out } = roundTrip(CLASS);
  assert.equal(out.kind, 'class');
  const cls = (m) => sorted(m.classes.map((c) => [c.title, c.stereotype, c.attrs.map((a) => a.text).join(','), c.methods.map((a) => a.text).join(',')].join('|')));
  assert.deepEqual(cls(after), cls(before));
  const title = (m) => (id) => m.classes.find((c) => c.id === id).title;
  const rels = (m) => sorted(m.rels.map((r) => [title(m)(r.from), title(m)(r.to), r.start, r.end, r.dashed, r.label].join('|')));
  assert.deepEqual(rels(after), rels(before));
  assert.match(out.text, /^ {2}class List~T~ \{$/m);
});

test('export: the selection limits what is exported and empty selections give an error', () => {
  const els = boardOf('flowchart TD\na[A] --> b[B]\nb --> c[C]');
  const out = X.mermaid(els, ['n:a', 'n:b'], boxOf(els));
  const m = M.parse(out.text);
  assert.deepEqual(plain(m.nodes.map((n) => n.text)), ['A', 'B']);
  assert.equal(m.edges.length, 1);
  assert.match(X.mermaid({ s: { type: 'stroke', points: [] } }, [], () => null).error, /Mermaid/);
  assert.match(X.mermaid({}, [], () => null).error, /Mermaid/);
});

test('export: pdf writes one page with a DCT image and a valid xref table', () => {
  const jpeg = new Uint8Array([0xff, 0xd8, 0xff, 0x00, 0x0a, 0x25, 0xff, 0xd9]);
  const bytes = X.pdf(jpeg, 200, 100, 150, 75);
  assert.ok(bytes instanceof Uint8Array || Object.prototype.toString.call(bytes) === '[object Uint8Array]');
  const s = Buffer.from(bytes).toString('latin1');
  assert.ok(s.startsWith('%PDF-1.4\n'));
  assert.ok(s.endsWith('%%EOF\n'));
  assert.match(s, /\/MediaBox \[0 0 150 75\]/);
  assert.match(s, /\/Width 200 \/Height 100/);
  assert.match(s, /\/Filter \/DCTDecode/);
  assert.match(s, /\/Length 8\b/);
  const at = s.indexOf('stream\n', s.indexOf('/DCTDecode')) + 7;
  assert.deepEqual([...bytes.slice(at, at + 8)], [...jpeg]);
  const start = Number(/startxref\n(\d+)\n%%EOF/.exec(s)[1]);
  assert.ok(s.startsWith('xref\n0 6\n', start));
  const rows = s.slice(start).split('\n').slice(3, 8);
  rows.forEach((r, i) => {
    assert.match(r, /^\d{10} 00000 n $/);
    assert.ok(s.startsWith(`${i + 1} 0 obj`, Number(r.slice(0, 10))), `object ${i + 1}`);
  });
  assert.match(s, /trailer\n<< \/Size 6 \/Root 1 0 R >>/);
});

test('export: Mermaid entity codes decode on import', () => {
  const m = M.parse('flowchart LR\n  a["#quot;x#quot; #amp; #lt;b#gt; #35; #9829; #unknown;"] -->|"#124;"| b');
  assert.equal(m.nodes[0].text, '"x" & <b> # ♥ #unknown;');
  assert.equal(m.edges[0].label, '|');
});

test('export: every free-text field is escaped and re-imports unchanged', () => {
  const seq = {
    a: { type: 'lifeline', x: 0, y: 0, w: 120, h: 400, text: 'Khách; "VIP"', kind: 'actor' },
    b: { type: 'lifeline', x: 300, y: 0, w: 120, h: 400, text: 'Máy chủ', kind: 'object' },
    f: { type: 'frame', x: -20, y: 80, w: 460, h: 200, text: 'alt', label: 'có; "thẻ"', dividers: [100], guards: ['không; thẻ'] },
    m: { type: 'arrow', from: 'a', to: 'b', fromAt: [0.5, 0.4], toAt: [0.5, 0.4], msg: 'sync', label: 'gửi' },
    n: { type: 'arrow', from: 'b', to: 'a', fromAt: [0.5, 0.6], toAt: [0.5, 0.6], msg: 'return', label: 'trả' },
  };
  const s = M.parse(X.mermaid(seq, [], boxOf(seq)).text);
  assert.equal(s.skipped, 0);
  assert.deepEqual(plain(s.parts.map((p) => p.text)), ['Khách; "VIP"', 'Máy chủ']);
  assert.deepEqual(plain(s.steps.filter((x) => x.t === 'frame' || x.t === 'split').map((x) => x.label)), ['có; "thẻ"', 'không; thẻ']);

  const cls = {
    c1: { type: 'record', x: 0, y: 0, w: 200, title: 'Đơn', sections: [[{ text: '+ma: string' }], [{ text: '+tinh(): Map{a}' }]] },
    c2: { type: 'record', x: 400, y: 0, w: 200, title: 'Dòng', sections: [] },
    r: { type: 'arrow', from: 'c1', to: 'c2', headEnd: 'arrow', label: 'có; "nhiều"' },
  };
  const c = M.parse(X.mermaid(cls, [], boxOf(cls)).text);
  assert.equal(c.skipped, 0);
  assert.equal(c.rels[0].label, 'có; "nhiều"');
  assert.equal(c.classes.find((k) => k.title === 'Đơn').methods[0].text, '+tinh(): Map{a}');
  const out = X.mermaid(seq, [], boxOf(seq)).text;
  assert.ok(!/;/.test(out.replace(/#\w+;/g, '')), out);

  const er = {
    e1: { type: 'record', x: 0, y: 0, w: 200, title: 'KH', sections: [[{ text: 'ma: int', key: 'pk' }]] },
    e2: { type: 'record', x: 400, y: 0, w: 200, title: 'ĐH', sections: [[{ text: 'ma: int', key: 'pk' }]] },
    r: { type: 'arrow', from: 'e1', to: 'e2', headStart: 'crow-one', headEnd: 'crow-zero-many', label: 'đặt; "nhiều"' },
  };
  const e = M.parse(X.mermaid(er, [], boxOf(er)).text);
  assert.equal(e.skipped, 0);
  assert.equal(e.rels[0].label, 'đặt; "nhiều"');
});

test('export: braces in class members, stereotypes and ER rows are escaped and re-import unchanged', () => {
  const cls = {
    c1: { type: 'record', x: 0, y: 0, w: 200, title: 'Khối', stereotype: 'x}y', sections: [[{ text: '}' }, { text: '+a: Map{' }], [{ text: '+b(): } {' }]] },
  };
  const out = X.mermaid(cls, [], boxOf(cls)).text;
  const body = out.slice(out.indexOf('{') + 1, out.lastIndexOf('}'));
  assert.ok(!/[{}]/.test(body), out);
  const c = M.parse(out);
  assert.equal(c.skipped, 0, out);
  const k = c.classes.find((x) => x.title === 'Khối');
  assert.equal(k.stereotype, '«x}y»');
  assert.deepEqual(plain(k.attrs.map((a) => a.text)), ['}', '+a: Map{']);
  assert.deepEqual(plain(k.methods.map((a) => a.text)), ['+b(): } {']);

  const er = {
    e1: { type: 'record', x: 0, y: 0, w: 200, title: 'KH', sections: [[{ text: 'ma: Map{a}', key: 'pk' }, { text: 'x}: int' }]] },
  };
  const eout = X.mermaid(er, [], boxOf(er)).text;
  const ebody = eout.slice(eout.indexOf('{') + 1, eout.lastIndexOf('}'));
  assert.ok(!/[{}]/.test(ebody), eout);
  const e = M.parse(eout);
  assert.equal(e.skipped, 0, eout);
  assert.deepEqual(plain(e.ents[0].rows.map((r) => r.text)), ['ma: Map{a}', 'x}: int']);
});
