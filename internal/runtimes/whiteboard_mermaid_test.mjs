import { test } from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import { bootBoard, hello, walk, moduleSrc, plain, VIEWER } from './testdata/whiteboard.mjs';

const PARSE = moduleSrc('diagram-parse'), SRC = moduleSrc('mermaid');

function pure() {
  const window = { Whiteboard: { register() {} } };
  const ctx = vm.createContext({ window });
  vm.runInContext(PARSE, ctx);
  vm.runInContext(SRC, ctx);
  return window.__wbMermaid;
}
const M = pure();
const plainM = (v) => JSON.parse(JSON.stringify(v));
const values = (o) => Object.values(o);
const byText = (items, text) => items.find((i) => i.el.text === text || i.el.title === text);
const arrows = (items) => items.filter((i) => i.el.type === 'arrow');
const overlap = (a, b) => a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;

test('mermaid: detect recognises the four headers after comments, fences and blank lines', () => {
  assert.equal(M.detect('flowchart LR\nA-->B'), 'flowchart');
  assert.equal(M.detect('\n%% hi\ngraph TD;A-->B'), 'flowchart');
  assert.equal(M.detect('```mermaid\nsequenceDiagram\nA->>B: x\n```'), 'sequence');
  assert.equal(M.detect('erDiagram\n'), 'er');
  assert.equal(M.detect('  classDiagram\n'), 'class');
  assert.equal(M.detect('flowchart'), 'flowchart');
  assert.equal(M.detect('hello flowchart'), null);
  assert.equal(M.detect('graphic design'), null);
  assert.equal(M.detect('pie title x'), null);
  assert.equal(M.detect(''), null);
});

test('mermaid: flowchart node shapes map to flow kinds with their text', () => {
  const m = M.parse([
    'flowchart TD',
    'a[Process] --> b(Rounded)',
    'c([Stadium]) --> d{Decision?}',
    'e[(Database)] --> f((Circle))',
    'g[/Data/] --> h[\\Alt\\]',
    'i[[Sub]] --> j{{Prep}}',
    'k>Flag] --> l[/Trap\\]',
    'm["Quoted (with) [brackets]"] --> n',
    'o(((Double)))',
  ].join('\n'));
  const kind = Object.fromEntries(m.nodes.map((n) => [n.id, n.kind]));
  assert.deepEqual(kind, {
    a: 'flow.process', b: 'rounded', c: 'flow.terminator', d: 'flow.decision', e: 'flow.database', f: 'flow.connector',
    g: 'flow.data', h: 'flow.data', i: 'flow.predefined', j: 'flow.preparation', k: 'flow.offpage', l: 'flow.manual-input',
    m: 'flow.process', n: 'flow.process', o: 'flow.connector',
  });
  const text = Object.fromEntries(m.nodes.map((n) => [n.id, n.text]));
  assert.equal(text.d, 'Decision?');
  assert.equal(text.m, 'Quoted (with) [brackets]');
  assert.equal(text.n, 'n');
  assert.equal(m.dir, 'TB');
  assert.equal(m.skipped, 0);
});

test('mermaid: flowchart edges keep labels, arrow styles, chains and & fan-out', () => {
  const m = M.parse([
    'graph LR',
    'A --> B',
    'A --- C',
    'A -.-> D',
    'A ==> E',
    'A -->|yes| F',
    'A -- no --> G',
    'A -. maybe .-> H',
    'A == sure ==> I',
    'J <--> K',
    'L --o M',
    'N --x O',
    'P --> Q --> R',
    'S & T --> U & V',
    'W-->X;X-->|ok|Y',
  ].join('\n'));
  const e = (f, t) => m.edges.find((x) => x.from === f && x.to === t);
  assert.deepEqual(plain(e('A', 'B')), { from: 'A', to: 'B', label: '', start: 'none', end: 'arrow', style: 'solid' });
  assert.equal(e('A', 'C').end, 'none');
  assert.equal(e('A', 'D').style, 'dashed');
  assert.equal(e('A', 'E').style, 'thick');
  assert.equal(e('A', 'F').label, 'yes');
  assert.equal(e('A', 'G').label, 'no');
  assert.equal(e('A', 'G').end, 'arrow');
  assert.equal(e('A', 'H').label, 'maybe');
  assert.equal(e('A', 'H').style, 'dashed');
  assert.equal(e('A', 'I').label, 'sure');
  assert.equal(e('A', 'I').style, 'thick');
  assert.deepEqual([e('J', 'K').start, e('J', 'K').end], ['arrow', 'arrow']);
  assert.equal(e('L', 'M').end, 'circle');
  assert.equal(e('N', 'O').end, 'bar');
  assert.ok(e('P', 'Q') && e('Q', 'R'));
  for (const [f, t] of [['S', 'U'], ['S', 'V'], ['T', 'U'], ['T', 'V']]) assert.ok(e(f, t), f + t);
  assert.ok(e('W', 'X') && e('X', 'Y'));
  assert.equal(e('X', 'Y').label, 'ok');
  assert.equal(m.dir, 'LR');
  assert.equal(m.skipped, 0);
});

test('mermaid: subgraphs group their nodes, nest, and unsupported lines are counted', () => {
  const m = M.parse([
    'flowchart TB',
    '%% a comment',
    'subgraph one [Nhóm một]',
    '  direction LR',
    '  a1 --> a2',
    '  subgraph inner',
    '    b1',
    '  end',
    'end',
    'subgraph "Hai"',
    '  c1',
    'end',
    'a2 --> c1',
    'classDef big fill:#f00',
    'class a1 big',
    'style a2 fill:#0f0',
    'click a1 callback',
    'a1@{ shape: rect }',
  ].join('\n'));
  const g = (title) => m.groups.find((x) => x.title === title);
  assert.deepEqual(plain(g('Nhóm một').members), ['a1', 'a2']);
  assert.equal(g('inner').parent, 'one');
  assert.deepEqual(plain(g('inner').members), ['b1']);
  assert.deepEqual(plain(g('Hai').members), ['c1']);
  assert.equal(m.skipped, 5);
});

test('mermaid: input over the caps is refused before building anything', () => {
  assert.ok(M.parse('flowchart TD\n' + 'x'.repeat(50001)).error);
  const many = ['flowchart TD', ...Array.from({ length: 501 }, (_, i) => `n${i}`)].join('\n');
  assert.ok(M.parse(many).error);
  assert.equal(M.parse(['flowchart TD', ...Array.from({ length: 500 }, (_, i) => `n${i}`)].join('\n')).error, undefined);
  const nest = (n) => ['flowchart TD', ...Array.from({ length: n }, (_, i) => `subgraph g${i}`), 'X'].join('\n');
  assert.equal(M.parse(nest(50)).error, undefined);
  assert.ok(M.build(M.parse(nest(50))).items.length > 50);
  assert.match(M.parse(nest(51)).error, /50/);
  assert.ok(M.parse(nest(2000)).error);
  const groups = ['flowchart TD', ...Array.from({ length: 300 }, (_, i) => `n${i}`), ...Array.from({ length: 201 }, (_, i) => `subgraph s${i}\nend`)].join('\n');
  assert.ok(M.parse(groups).error);
});

test('mermaid: hostile input parses fast and never evaluates anything', () => {
  const t0 = Date.now();
  M.parse('flowchart TD\n' + 'A' + '-'.repeat(20000) + '\n' + '['.repeat(10000) + '\n' + 'A["' + '('.repeat(20000));
  M.parse('sequenceDiagram\n' + 'A' + '-'.repeat(40000));
  M.parse('classDiagram\n' + 'A' + ' '.repeat(40000) + 'x');
  M.parse('erDiagram\n' + 'A ' + '|'.repeat(40000));
  assert.ok(M.parse('flowchart TD\n' + Array(12000).fill('a').join('&') + ' --> ' + Array(12000).fill('b').join('&')).nodes.length === 2);
  assert.ok(M.parse('flowchart TD\n' + Array.from({ length: 250 }, (_, i) => 'l' + i).join('&') + ' --> ' + Array.from({ length: 250 }, (_, i) => 'r' + i).join('&')).error);
  assert.ok(M.parse('flowchart TD\n' + Array.from({ length: 9000 }, (_, i) => 'x' + i).join('&')).error);
  assert.ok(M.parse('sequenceDiagram\n' + 'A->>B: x\n'.repeat(1600)).error);
  assert.ok(Date.now() - t0 < 1000, 'took ' + (Date.now() - t0));
  const m = M.parse('flowchart TD\nA["constructor"] --> __proto__');
  assert.equal(m.nodes.length, 2);
  assert.equal({}.polluted, undefined);
});

test('mermaid: layered layout ranks by longest path, spaces evenly and never overlaps', () => {
  const nodes = ['a', 'b', 'c', 'd', 'e'].map((id) => ({ id, w: 100, h: 50 }));
  const pos = M.layered(nodes, [['a', 'b'], ['a', 'c'], ['b', 'd'], ['c', 'd'], ['a', 'd'], ['d', 'e'], ['e', 'a']], 'TB');
  assert.ok(pos.a.y < pos.b.y && pos.b.y === pos.c.y && pos.c.y < pos.d.y && pos.d.y < pos.e.y);
  const boxes = Object.values(pos).map((p) => ({ ...p, w: 100, h: 50 }));
  for (const [i, a] of boxes.entries()) for (const b of boxes.slice(i + 1)) assert.ok(!overlap(a, b));
  const lr = M.layered(nodes.slice(0, 3), [['a', 'b'], ['b', 'c']], 'LR');
  assert.ok(lr.a.x < lr.b.x && lr.b.x < lr.c.x && lr.a.y === lr.b.y);
  const bt = M.layered(nodes.slice(0, 2), [['a', 'b']], 'BT');
  assert.ok(bt.a.y > bt.b.y);
  const rl = M.layered(nodes.slice(0, 2), [['a', 'b']], 'RL');
  assert.ok(rl.a.x > rl.b.x);
  const self = M.layered([{ id: 'x', w: 10, h: 10 }], [['x', 'x'], ['x', 'gone']], 'TB');
  assert.deepEqual(plain(self), { x: { x: 0, y: 0 } });
});

test('mermaid: barycentre ordering uncrosses a twisted bipartite graph', () => {
  const nodes = ['a', 'b', 'c', 'x', 'y', 'z'].map((id) => ({ id, w: 40, h: 40 }));
  const pos = M.layered(nodes, [['a', 'z'], ['b', 'y'], ['c', 'x']], 'TB');
  assert.ok(pos.z.x < pos.y.x && pos.y.x < pos.x.x);
});

test('mermaid: tree layout puts children under (or right of) their parent, centred, without overlap', () => {
  const nodes = ['r', 'a', 'b', 'a1', 'a2', 'b1'].map((id) => ({ id, w: 100, h: 40 }));
  const edges = [['r', 'a'], ['r', 'b'], ['a', 'a1'], ['a', 'a2'], ['b', 'b1']];
  const td = M.tree(nodes, edges, 'r', 'TB');
  assert.ok(td.a.y > td.r.y && td.a1.y > td.a.y && td.a1.y === td.b1.y);
  assert.equal(td.a.x + 50, (td.a1.x + td.a2.x) / 2 + 50);
  assert.ok(td.r.x > td.a.x && td.r.x < td.b.x);
  const boxes = Object.values(td).map((p) => ({ ...p, w: 100, h: 40 }));
  for (const [i, a] of boxes.entries()) for (const b of boxes.slice(i + 1)) assert.ok(!overlap(a, b));
  const lr = M.tree(nodes, edges, 'r', 'LR');
  assert.ok(lr.a.x > lr.r.x && lr.a1.x > lr.a.x && lr.a.y < lr.b.y);
});

test('mermaid: build turns a flowchart into shapes, arrows and section containers laid out without overlap', () => {
  const m = M.parse('flowchart TD\nsubgraph s [Khối]\nA[Start] --> B{Ok?}\nend\nB -->|yes| C([End])\nB -.-> D\nB ==> A');
  const { items } = plainM(M.build(m));
  const shapes = items.filter((i) => i.el.type === 'shape');
  assert.equal(shapes.length, 4);
  assert.equal(byText(items, 'Ok?').el.kind, 'flow.decision');
  const box = (i) => ({ x: i.el.x, y: i.el.y, w: i.el.w, h: i.el.h });
  for (const [k, a] of shapes.entries()) for (const b of shapes.slice(k + 1)) assert.ok(!overlap(box(a), box(b)));
  assert.ok(Math.min(...shapes.map((s) => s.el.x)) >= 0 && Math.min(...items.filter((i) => i.el.y !== undefined).map((s) => s.el.y)) === 0);
  const sec = items.find((i) => i.el.type === 'container');
  assert.equal(sec.el.text, 'Khối');
  assert.equal(sec.back, true);
  for (const t of ['Start', 'Ok?']) {
    const b = box(byText(items, t));
    assert.ok(b.x > sec.el.x && b.y > sec.el.y && b.x + b.w < sec.el.x + sec.el.w && b.y + b.h < sec.el.y + sec.el.h, t);
  }
  const keys = new Set(items.map((i) => i.key));
  const as = arrows(items);
  assert.equal(as.length, 4);
  for (const a of as) assert.ok(keys.has(a.el.from) && keys.has(a.el.to));
  const yes = as.find((a) => a.el.label === 'yes');
  assert.equal(yes.el.from, byText(items, 'Ok?').key);
  assert.equal(as.find((a) => a.el.lineStyle === 'dashed').el.headEnd, 'arrow');
  assert.equal(as.find((a) => a.el.strokeWidth === 4).el.to, byText(items, 'Start').key);
});

test('mermaid: sequence participants, messages, activations, frames and notes', () => {
  const m = M.parse([
    'sequenceDiagram',
    'autonumber',
    'participant A as Alice',
    'actor B as Bob',
    'A->>+B: Hello',
    'B-->>-A: Hi',
    'A-)C: async',
    'A->B: plain',
    'A-xB: lost',
    'A->>A: think',
    'alt is ok',
    '  B->>C: yes',
    'else not ok',
    '  B->>C: no',
    'end',
    'loop every min',
    '  activate C',
    '  C->>A: ping',
    '  deactivate C',
    'end',
    'Note right of A: n1',
    'Note over A,B: shared',
    'rect rgb(0,0,0)',
    'A->>B: in rect',
    'end',
  ].join('\n'));
  assert.equal(m.skipped, 2);
  const { items } = plainM(M.build(m));
  const lifes = items.filter((i) => i.el.type === 'lifeline');
  assert.deepEqual(lifes.map((l) => l.el.text), ['Alice', 'Bob', 'C']);
  assert.deepEqual(lifes.map((l) => l.el.kind), ['object', 'actor', 'object']);
  assert.ok(lifes[0].el.x < lifes[1].el.x && lifes[1].el.x < lifes[2].el.x);
  assert.equal(new Set(lifes.map((l) => l.el.h)).size, 1);
  const msgs = arrows(items);
  assert.equal(msgs.length, 10);
  const by = (label) => msgs.find((a) => a.el.label === label).el;
  assert.equal(by('Hello').msg, 'sync');
  assert.equal(by('Hi').msg, 'return');
  assert.equal(by('async').msg, 'async');
  assert.equal(by('plain').headEnd, 'none');
  assert.equal(by('lost').headEnd, 'bar');
  assert.equal(by('Hello').route, 'straight');
  const life = (key) => lifes.find((l) => l.key === key).el;
  const yOf = (a, end) => life(a[end ? 'to' : 'from']).y + a[end ? 'toAt' : 'fromAt'][1] * life(a[end ? 'to' : 'from']).h;
  assert.ok(yOf(by('Hello')) < yOf(by('Hi')));
  assert.equal(yOf(by('Hello')), yOf(by('Hello'), true));
  assert.deepEqual(plain(by('Hello').fromAt)[0], 0.5);
  const self = by('think');
  assert.equal(self.from, self.to);
  assert.equal(self.points.length, 2);
  assert.ok(yOf(self, true) > yOf(self));
  const bob = life(by('Hello').to);
  assert.equal(bob.activations.length, 1);
  const [a0, a1] = bob.activations[0];
  assert.ok(Math.abs(bob.y + 64 + a0 - yOf(by('Hello'))) < 1 && Math.abs(bob.y + 64 + a1 - yOf(by('Hi'))) < 1);
  const c = life(by('ping').from);
  assert.equal(c.activations.length, 1);
  const frames = items.filter((i) => i.el.type === 'frame');
  assert.equal(frames.length, 2);
  const alt = frames.find((f) => f.el.text === 'alt').el;
  assert.equal(alt.label, 'is ok');
  assert.deepEqual(plain(alt.guards), ['not ok']);
  assert.equal(alt.dividers.length, 1);
  assert.ok(alt.y < yOf(by('yes')) && alt.y + alt.dividers[0] > yOf(by('yes')) && alt.y + alt.dividers[0] < yOf(by('no')) && alt.y + alt.h > yOf(by('no')));
  assert.equal(frames.find((f) => f.el.text === 'loop').el.label, 'every min');
  const notes = items.filter((i) => i.el.kind === 'uml.note');
  assert.deepEqual(notes.map((n) => n.el.text), ['n1', 'shared']);
  const shared = notes[1].el, alice = lifes[0].el, bobBox = lifes[1].el;
  assert.ok(shared.x < alice.x + alice.w / 2 && shared.x + shared.w > bobBox.x + bobBox.w / 2);
  assert.ok(notes[0].el.x > alice.x + alice.w / 2);
});

test('mermaid: erDiagram entities become records with keys and relationships get crow heads', () => {
  const m = M.parse([
    'erDiagram',
    'CUSTOMER ||--o{ ORDER : places',
    'ORDER ||--|{ LINE-ITEM : contains',
    'CUSTOMER }|..|{ DELIVERY-ADDRESS : "uses"',
    'PERSON |o--o| CAR : drives',
    'CUSTOMER {',
    '  string id PK',
    '  string name "full name"',
    '  int addr_id FK',
    '  int both PK, FK',
    '}',
    'ORDER["Đơn hàng"] {',
    '  int id PK',
    '}',
  ].join('\n'));
  assert.equal(m.skipped, 0);
  const { items } = plainM(M.build(m));
  const recs = items.filter((i) => i.el.type === 'record');
  assert.equal(recs.length, 6);
  const cust = byText(items, 'CUSTOMER').el;
  assert.equal(cust.sections.length, 1);
  assert.deepEqual(plain(cust.sections[0]), [{ text: 'id: string', key: 'pk' }, { text: 'name: string' }, { text: 'addr_id: int', key: 'fk' }, { text: 'both: int', key: 'pkfk' }]);
  assert.ok(byText(items, 'Đơn hàng'));
  const rel = (label) => arrows(items).find((a) => a.el.label === label).el;
  assert.deepEqual([rel('places').headStart, rel('places').headEnd], ['crow-one', 'crow-zero-many']);
  assert.deepEqual([rel('contains').headStart, rel('contains').headEnd], ['crow-one', 'crow-one-many']);
  assert.deepEqual([rel('uses').headStart, rel('uses').headEnd, rel('uses').lineStyle], ['crow-one-many', 'crow-one-many', 'dashed']);
  assert.deepEqual([rel('drives').headStart, rel('drives').headEnd], ['crow-zero-one', 'crow-zero-one']);
  assert.equal(rel('places').from, byText(items, 'CUSTOMER').key);
  const boxes = recs.map((r) => ({ x: r.el.x, y: r.el.y, w: r.el.w, h: M.recordHeight(r.el) }));
  for (const [i, a] of boxes.entries()) for (const b of boxes.slice(i + 1)) assert.ok(!overlap(a, b));
});

test('mermaid: classDiagram classes, members, methods, stereotypes and UML relations', () => {
  const m = M.parse([
    'classDiagram',
    'class Animal {',
    '  <<abstract>>',
    '  +String name',
    '  +int age',
    '  +makeSound() void',
    '}',
    'class Shape~T~',
    '<<interface>> Shape',
    'Duck : +swim()',
    'Duck : +String beak',
    'Animal <|-- Duck',
    'Car *-- Wheel : has',
    'Pond o-- Duck',
    'Duck --> Pond : lives',
    'Duck ..> Food',
    'Square ..|> Shape',
    'A "1" --> "*" B : owns',
    'X -- Y',
    'note for Duck "quack"',
  ].join('\n'));
  assert.equal(m.skipped, 1);
  const { items } = plainM(M.build(m));
  const animal = byText(items, 'Animal').el;
  assert.equal(animal.type, 'record');
  assert.equal(animal.stereotype, '«abstract»');
  assert.deepEqual(plain(animal.sections), [[{ text: '+String name' }, { text: '+int age' }], [{ text: '+makeSound() void' }]]);
  assert.equal(byText(items, 'Shape<T>').el.stereotype, '«interface»');
  assert.deepEqual(plain(byText(items, 'Duck').el.sections), [[{ text: '+String beak' }], [{ text: '+swim()' }]]);
  const key = (t) => byText(items, t).key;
  const rel = (a, b) => arrows(items).find((x) => x.el.from === key(a) && x.el.to === key(b)).el;
  assert.deepEqual([rel('Animal', 'Duck').headStart, rel('Animal', 'Duck').headEnd], ['triangle', 'none']);
  assert.deepEqual([rel('Car', 'Wheel').headStart, rel('Car', 'Wheel').label], ['diamond', 'has']);
  assert.equal(rel('Pond', 'Duck').headStart, 'diamond-open');
  assert.deepEqual([rel('Duck', 'Pond').headEnd, rel('Duck', 'Pond').headStart], ['open', 'none']);
  assert.deepEqual([rel('Duck', 'Food').headEnd, rel('Duck', 'Food').lineStyle], ['open', 'dashed']);
  assert.deepEqual([rel('Square', 'Shape<T>').headEnd, rel('Square', 'Shape<T>').lineStyle], ['triangle', 'dashed']);
  assert.equal(rel('A', 'B').label, '1 owns *');
  assert.deepEqual([rel('X', 'Y').headStart, rel('X', 'Y').headEnd], ['none', 'none']);
  assert.ok(byText(items, 'Animal').el.y < byText(items, 'Duck').el.y);
  assert.ok(byText(items, 'Shape<T>').el.y < byText(items, 'Square').el.y);
});

test('mermaid: arrange lays out the chosen elements, keeps their top-left corner and clears waypoints of moved arrows', () => {
  const els = {
    a: { type: 'shape', x: 500, y: 300, w: 100, h: 50 },
    b: { type: 'shape', x: 100, y: 900, w: 100, h: 50 },
    c: { type: 'shape', x: 900, y: 100, w: 100, h: 50 },
    s: { type: 'shape', x: 0, y: 0, w: 10, h: 10 },
    ab: { type: 'arrow', from: 'a', to: 'b', points: [[1, 2]] },
    bc: { type: 'arrow', from: 'b', to: 'c' },
    sx: { type: 'arrow', from: 's', to: [5, 5], points: [[3, 3]] },
  };
  const box = (id) => ({ x: els[id].x, y: els[id].y, w: els[id].w, h: els[id].h });
  const out = M.arrange(els, ['a', 'b', 'c', 'ab', 'bc'], 'TB', box);
  assert.ok(out.a.y < out.b.y && out.b.y < out.c.y);
  assert.equal(Math.min(out.a.x, out.b.x, out.c.x), 100);
  assert.equal(Math.min(out.a.y, out.b.y, out.c.y), 100);
  assert.deepEqual(plain(out.ab), { fromSide: 'bottom', toSide: 'top', points: null });
  assert.deepEqual(plain(out.bc), { fromSide: 'bottom', toSide: 'top' });
  assert.equal(out.s, undefined);
  assert.equal(out.sx, undefined);
  const lr = M.arrange(els, ['a', 'b', 'c'], 'LR', box);
  assert.ok(lr.a.x < lr.b.x && lr.b.x < lr.c.x);
});

test('mermaid: arrange uses a tree for mind maps (left to right) and org charts (top down)', () => {
  const t = (kind, x, y) => ({ type: 'shape', kind, x, y, w: 120, h: 40 });
  const mind = { r: t('mind.topic-central', 0, 0), a: t('mind.topic', 0, 300), b: t('mind.topic', 0, 600), a1: t('mind.topic', 50, 50), ra: { type: 'arrow', from: 'r', to: 'a' }, rb: { type: 'arrow', from: 'r', to: 'b' }, aa: { type: 'arrow', from: 'a', to: 'a1' } };
  const box = (els) => (id) => ({ x: els[id].x, y: els[id].y, w: els[id].w, h: els[id].h });
  const m = M.arrange(mind, Object.keys(mind), 'TB', box(mind));
  assert.ok(m.a.x > m.r.x && m.a1.x > m.a.x && m.a.y < m.b.y);
  const org = { r: t('org.card', 400, 400), a: t('org.card', 0, 0), b: t('org.card', 10, 10), ra: { type: 'arrow', from: 'r', to: 'a' }, rb: { type: 'arrow', from: 'r', to: 'b' } };
  const o = M.arrange(org, Object.keys(org), 'LR', box(org));
  assert.ok(o.a.y > o.r.y && o.a.y === o.b.y && o.a.x < o.b.x);
});

test('mermaid: arrange spaces lifelines evenly in a row and carries self-message waypoints', () => {
  const life = (x) => ({ type: 'lifeline', x, y: 50, w: 120, h: 300 });
  const els = { l1: life(0), l2: life(130), l3: life(900), m: { type: 'arrow', from: 'l2', to: 'l2', points: [[230, 100], [230, 130]] } };
  const box = (id) => ({ x: els[id].x, y: els[id].y, w: els[id].w, h: els[id].h });
  const out = M.arrange(els, ['l1', 'l2', 'l3', 'm'], 'TB', box);
  const xs = [out.l1?.x ?? 0, out.l2.x, out.l3.x];
  assert.equal(xs[1] - xs[0], xs[2] - xs[1]);
  assert.ok(xs[1] - xs[0] >= 160);
  assert.equal(out.l2.y, undefined);
  assert.deepEqual(plain(out.m.points), [[230 + out.l2.x - 130, 100], [230 + out.l2.x - 130, 130]]);
});

const inside = (b, [x, y]) => x > b.x + 2 && x < b.x + b.w - 2 && y > b.y + 2 && y < b.y + b.h - 2;
function crossings(elements) {
  const wb = bootBoard([]).wb, state = { elements }, out = [];
  const boxes = Object.entries(elements).filter(([, e]) => e.type !== 'arrow' && e.type !== 'container').map(([id, e]) => [id, { x: e.x, y: e.y, w: e.w, h: e.h ?? M.recordHeight(e) }]);
  for (const [aid, a] of Object.entries(elements)) {
    if (a.type !== 'arrow') continue;
    const pts = wb.arrowPoints(state, a);
    for (let i = 1; i < pts.length; i++) {
      const [x0, y0] = pts[i - 1], [x1, y1] = pts[i], n = Math.ceil(Math.hypot(x1 - x0, y1 - y0) / 2);
      for (let k = 0; k <= n; k++) {
        const q = [x0 + ((x1 - x0) * k) / n, y0 + ((y1 - y0) * k) / n];
        for (const [bid, b] of boxes) if (bid !== a.from && bid !== a.to && inside(b, q)) out.push(`${aid} crosses ${bid}`);
      }
    }
  }
  return [...new Set(out)];
}
const asBoard = (items) => Object.fromEntries(items.map((i) => [i.key, i.el]));

test('mermaid: long edges get waypoints through the free slots of the ranks they skip, so no edge crosses a node', () => {
  for (const dir of ['TD', 'LR', 'BT', 'RL']) {
    const m = M.parse([`flowchart ${dir}`, 'A --> B --> C --> D --> E', 'A --> E', 'A --> D', 'B --> X --> Y --> E', 'C --> Z', 'E --> B', 'A[Một nút có chữ rất dài ở đây] --> W'].join('\n'));
    const { items } = plainM(M.build(m));
    assert.deepEqual(crossings(asBoard(items)), [], dir);
    const long = arrows(items).find((a) => a.el.from === 'n:A' && a.el.to === 'n:E');
    assert.ok(long.el.points.length >= 4, dir);
  }
  const er = plainM(M.build(M.parse('erDiagram\nA ||--o{ B : x\nB ||--o{ C : y\nC ||--o{ D : z\nA ||--o{ D : w\nA ||--o{ C : v')));
  assert.deepEqual(crossings(asBoard(er.items)), []);
});

test('mermaid: subgraph containers never cover nodes outside them', () => {
  const m = M.parse(['flowchart TD', 'subgraph g [Nhóm]', 'B', 'E', 'subgraph h [Trong]', 'F', 'end', 'end', 'subgraph k [Khác]', 'C', 'end', 'A --> B', 'A --> C', 'B --> D', 'C --> E', 'D --> F', 'E --> F'].join('\n'));
  const { items } = plainM(M.build(m));
  const secs = items.filter((i) => i.el.type === 'container'), shapes = items.filter((i) => i.el.type === 'shape');
  assert.equal(secs.length, 3);
  const members = { 'g:g': ['B', 'E', 'F'], 'g:h': ['F'], 'g:k': ['C'] };
  const box = (e) => ({ x: e.x, y: e.y, w: e.w, h: e.h });
  for (const sec of secs) {
    for (const sh of shapes) {
      const mine = members[sec.key].includes(sh.el.text);
      const b = box(sh.el), c = box(sec.el);
      if (mine) assert.ok(b.x > c.x && b.y > c.y && b.x + b.w < c.x + c.w && b.y + b.h < c.y + c.h, `${sh.el.text} in ${sec.key}`);
      else assert.ok(!overlap(b, c), `${sh.el.text} outside ${sec.key}`);
    }
  }
  assert.ok(!overlap(box(secs.find((x) => x.key === 'g:k').el), box(secs.find((x) => x.key === 'g:g').el)));
});

test('mermaid: arrange moves sections, frames and pools with their contents, writes fresh sides and keeps self-loops attached', () => {
  const els = {
    sec: { type: 'container', x: 0, y: 0, w: 300, h: 200 },
    a: { type: 'shape', x: 20, y: 20, w: 100, h: 50 },
    fr: { type: 'frame', x: 1000, y: 1000, w: 300, h: 200 },
    f1: { type: 'shape', x: 1020, y: 1050, w: 100, h: 50 },
    pool: { type: 'lanes', x: 2000, y: 0, w: 400, h: 200 },
    p1: { type: 'shape', x: 2100, y: 50, w: 100, h: 50 },
    b: { type: 'shape', x: 600, y: 600, w: 100, h: 50 },
    ab: { type: 'arrow', from: 'a', to: 'b', fromSide: 'right', toSide: 'left' },
    bf: { type: 'arrow', from: 'b', to: 'fr', fromSide: 'left', toSide: 'right', fromRow: 1 },
    loop: { type: 'arrow', from: 'b', to: 'b', points: [[720, 610], [720, 640]] },
  };
  const box = (id) => ({ x: els[id].x, y: els[id].y, w: els[id].w, h: els[id].h });
  const out = M.arrange(els, Object.keys(els), 'TB', box);
  const moved = (id) => [(out[id]?.x ?? els[id].x) - els[id].x, (out[id]?.y ?? els[id].y) - els[id].y];
  assert.deepEqual(moved('a'), moved('sec'));
  assert.deepEqual(moved('f1'), moved('fr'));
  assert.deepEqual(moved('p1'), moved('pool'));
  const boxes = ['sec', 'fr', 'pool', 'b'].map((id) => ({ x: els[id].x + moved(id)[0], y: els[id].y + moved(id)[1], w: els[id].w, h: els[id].h }));
  for (const [i, p] of boxes.entries()) for (const q of boxes.slice(i + 1)) assert.ok(!overlap(p, q));
  assert.equal(out.ab.fromSide, null);
  assert.equal(out.ab.toSide, null);
  assert.equal(out.bf.fromSide, null);
  assert.equal(out.bf.toSide, 'top');
  const [dx, dy] = moved('b');
  assert.deepEqual(plain(out.loop.points), [[720 + dx, 610 + dy], [720 + dx, 640 + dy]]);
});

const GRAB = 'window.Whiteboard.register((api) => { window.api = api; });';
function board(elements = {}, me) {
  const env = bootBoard([PARSE, SRC, GRAB]);
  hello(env, elements, me);
  env.api = env.window.api;
  env.api.setView({ x: 0, y: 0, z: 1 });
  return env;
}
const els = (env) => plain(env.board.state.elements || {});
function paste(env, text, items = []) {
  let prevented = false;
  env.emitDoc('paste', { target: null, clipboardData: { items, getData: (t) => (t === 'text/plain' ? text : '') }, preventDefault() { prevented = true; } });
  return prevented;
}
const byLabel = (env, label) => { let b = null; walk(env.root, (n) => { if (!b && n.attrs?.['aria-label'] === label) b = n; }); return b; };
const toasts = (env) => { const out = []; walk(env.root, (n) => { if (n.cls?.has('wb-toast') && n.textContent) out.push(n.textContent); }); return out; };

test('mermaid: pasting a flowchart creates selected elements at the view centre as one undo step', () => {
  const env = board({ old: { type: 'shape', x: 0, y: 0, w: 10, h: 10 } });
  assert.equal(paste(env, 'flowchart LR\nA[Một] --> B[Hai]\nstyle A fill:#f00'), true);
  const now = els(env), ids = Object.keys(now).filter((id) => id !== 'old');
  assert.equal(ids.length, 3);
  assert.deepEqual(plain(env.api.selection).sort(), ids.sort());
  const shapes = ids.map((id) => now[id]).filter((e) => e.type === 'shape');
  const minX = Math.min(...shapes.map((s) => s.x)), maxX = Math.max(...shapes.map((s) => s.x + s.w));
  assert.ok(Math.abs((minX + maxX) / 2 - 400) < 2);
  const arrow = ids.map((id) => now[id]).find((e) => e.type === 'arrow');
  assert.ok(ids.includes(arrow.from) && ids.includes(arrow.to));
  assert.ok(toasts(env).some((t) => t.includes('1')));
  env.api.undo();
  assert.deepEqual(Object.keys(els(env)), ['old']);
});

test('mermaid: other pastes, text editing, images and viewers are left alone', () => {
  const env = board({});
  assert.equal(paste(env, 'just words'), false);
  const img = { kind: 'file', type: 'image/png', getAsFile: () => null };
  assert.equal(paste(env, 'flowchart TD\nA-->B', [img]), false);
  let prevented = false;
  env.emitDoc('paste', { target: { closest: () => ({}) }, clipboardData: { items: [], getData: () => 'graph TD\nA-->B' }, preventDefault() { prevented = true; } });
  assert.equal(prevented, false);
  assert.deepEqual(els(env), {});
  const v = board({}, VIEWER);
  assert.equal(paste(v, 'graph TD\nA-->B'), false);
  assert.deepEqual(els(v), {});
});

test('mermaid: too much input toasts and creates nothing', () => {
  const env = board({});
  paste(env, 'graph TD\n' + Array.from({ length: 600 }, (_, i) => `n${i}`).join('\n'));
  assert.deepEqual(els(env), {});
  assert.ok(toasts(env).length);
});

test('mermaid: the Dán Mermaid button opens a dialog whose Tạo button imports the text', () => {
  const env = board({});
  const btn = byLabel(env, 'Dán Mermaid');
  assert.ok(btn);
  btn.fire('click');
  const dlg = env.find('wb-mm-dialog');
  assert.ok(dlg && !dlg.hidden);
  const ta = env.find('wb-mm-text');
  ta.value = 'sequenceDiagram\nA->>B: hi';
  byLabel(env, 'Tạo sơ đồ').fire('click');
  assert.equal(dlg.hidden, true);
  const types = values(els(env)).map((e) => e.type).sort();
  assert.deepEqual(types, ['arrow', 'lifeline', 'lifeline']);
  btn.fire('click');
  env.find('wb-mm-text').value = 'nope';
  byLabel(env, 'Tạo sơ đồ').fire('click');
  assert.equal(dlg.hidden, false);
  assert.ok(toasts(env).length);
  byLabel(env, 'Đóng hộp Mermaid').fire('click');
  assert.equal(dlg.hidden, true);
  assert.equal(env.api.tool, 'select');
});

test('mermaid: Sắp xếp lays out the selection, or the whole board, as one undo step', () => {
  const env = board({
    a: { type: 'shape', x: 300, y: 300, w: 100, h: 50 }, b: { type: 'shape', x: 0, y: 0, w: 100, h: 50 },
    c: { type: 'shape', x: 700, y: 0, w: 100, h: 50 }, ab: { type: 'arrow', from: 'a', to: 'b' }, bc: { type: 'arrow', from: 'b', to: 'c' },
  });
  byLabel(env, 'Sắp xếp').fire('click');
  assert.ok(!env.find('wb-mm-arrange').hidden);
  byLabel(env, 'Sắp xếp từ trên xuống').fire('click');
  let e = els(env);
  assert.ok(e.a.y < e.b.y && e.b.y < e.c.y && e.a.x === e.b.x);
  env.api.undo();
  e = els(env);
  assert.deepEqual([e.a.x, e.a.y, e.b.x, e.c.x], [300, 300, 0, 700]);
  env.api.select(['a', 'b']);
  byLabel(env, 'Sắp xếp').fire('click');
  byLabel(env, 'Sắp xếp từ trái sang').fire('click');
  e = els(env);
  assert.ok(e.a.x < e.b.x && e.a.y === e.b.y);
  assert.equal(e.c.x, 700);
});

test('mermaid: viewers render nothing of the module UI', () => {
  const env = board({}, VIEWER);
  const btn = byLabel(env, 'Sắp xếp');
  btn?.fire('click');
  const dlg = env.find('wb-mm-dialog'), menu = env.find('wb-mm-arrange');
  assert.ok(!dlg || dlg.hidden);
  assert.ok(!menu || menu.hidden);
});

test('mermaid: built elements stay inside the server limits', () => {
  const acts = M.build(M.parse('sequenceDiagram\n' + 'A->>+B: go\nB-->>-A: ok\n'.repeat(60))).items;
  assert.equal(acts.find((i) => i.el.text === 'B').el.activations.length, 50);
  const alt = M.build(M.parse('sequenceDiagram\nalt a\nA->>B: x\n' + 'else b\n'.repeat(60) + 'end')).items.find((i) => i.el.type === 'frame').el;
  assert.equal(alt.dividers.length, 50);
  assert.equal(alt.guards.length, 50);
  const er = M.build(M.parse('erDiagram\nT {\n' + 'int c\n'.repeat(250) + '}')).items[0].el;
  assert.equal(er.sections[0].length, 200);
  const cls = M.build(M.parse('classDiagram\nclass K {\n' + '+a\n'.repeat(150) + '+m()\n'.repeat(150) + '}')).items[0].el;
  assert.equal(cls.sections.flat().length, 200);
  const long = 'Z'.repeat(3000);
  for (const src of ['erDiagram\n' + long, 'classDiagram\nclass ' + long, 'sequenceDiagram\n' + long + '->>B: x']) {
    for (const i of M.build(M.parse(src)).items) for (const v of [i.el.text, i.el.title]) assert.ok(!v || v.length <= 2000);
  }
  assert.deepEqual(M.build(M.parse('sequenceDiagram\nloop x\nend')).items.length, 0);
});

test('mermaid: arrange leaves locked elements where they are', () => {
  const els = { a: { type: 'shape', x: 0, y: 0, w: 100, h: 50 }, b: { type: 'shape', x: 500, y: 500, w: 100, h: 50, locked: true }, c: { type: 'shape', x: 900, y: 0, w: 100, h: 50 }, ab: { type: 'arrow', from: 'a', to: 'b' }, ac: { type: 'arrow', from: 'a', to: 'c' } };
  const out = M.arrange(els, Object.keys(els), 'TB', (id) => ({ x: els[id].x, y: els[id].y, w: els[id].w, h: els[id].h }));
  assert.equal(out.b, undefined);
  assert.ok(out.c && out.c.y > 0);
});

test('mermaid: element ids named like Object members arrange like any other id', () => {
  const els = Object.create(null);
  els['__proto__'] = { type: 'shape', x: 0, y: 0, w: 100, h: 50 };
  els.constructor = { type: 'shape', x: 500, y: 500, w: 100, h: 50 };
  els.e = { type: 'arrow', from: '__proto__', to: 'constructor' };
  const box = (id) => ({ x: els[id].x, y: els[id].y, w: els[id].w, h: els[id].h });
  const out = M.arrange(els, Object.keys(els), 'TB', box);
  assert.ok(Object.hasOwn(out, 'constructor'));
  assert.ok(out.constructor.y > (Object.hasOwn(out, '__proto__') ? out.__proto__.y : 0));
  const pos = M.layered([{ id: '__proto__', w: 10, h: 10 }, { id: 'toString', w: 10, h: 10 }], [['__proto__', 'toString']], 'TB');
  assert.ok(Object.hasOwn(pos, '__proto__') && pos.toString.y > pos.__proto__.y);
});

test('mermaid: an unexpected failure during import toasts instead of throwing out of the paste handler', () => {
  const env = board({});
  env.api.orderOp = () => { throw new Error('boom'); };
  assert.equal(paste(env, 'flowchart TD\nA --> B'), true);
  assert.ok(toasts(env).some((t) => /Không tạo được/.test(t)), toasts(env).join('|'));
});

test('mermaid: an import whose element would exceed the server record size toasts and creates nothing', () => {
  const env = board({});
  const rows = Array.from({ length: 24 }, (_, i) => `  int c${i}${'\u0001'.repeat(1990)}`);
  const text = ['erDiagram', 'BIG {', ...rows, '}'].join('\n');
  assert.ok(text.length < M.MAX_CHARS);
  assert.equal(paste(env, text), true);
  assert.deepEqual(els(env), {});
  assert.ok(toasts(env).some((t) => /quá lớn/.test(t)), toasts(env).join('|'));
});

test('mermaid: long edges over many ranks keep at most 50 waypoints, merged where collinear, and still cross no node', () => {
  for (const n of [30, 40, 60]) {
    const lines = ['flowchart TD', ...Array.from({ length: n - 1 }, (_, i) => `a${i} --> a${i + 1}`), `a${n - 1} --> a0`, `a0 --> a${n - 1}`];
    const { items } = plainM(M.build(M.parse(lines.join('\n'))));
    for (const a of arrows(items)) {
      if (a.el.points) assert.ok(a.el.points.length <= 50, `${n}: ${a.el.points.length}`);
      const p = a.el.points || [];
      for (let i = 2; i < p.length; i++) {
        const cross = (p[i - 1][0] - p[i - 2][0]) * (p[i][1] - p[i - 1][1]) - (p[i - 1][1] - p[i - 2][1]) * (p[i][0] - p[i - 1][0]);
        assert.notEqual(cross, 0, `${n}: collinear run kept`);
      }
    }
    if (n === 30) assert.deepEqual(crossings(asBoard(items)), []);
  }
  const els = Object.fromEntries(Array.from({ length: 40 }, (_, i) => [`s${i}`, { type: 'shape', x: i * 7, y: i * 3, w: 100, h: 50 }]));
  for (let i = 0; i < 39; i++) els[`e${i}`] = { type: 'arrow', from: `s${i}`, to: `s${i + 1}` };
  els.back = { type: 'arrow', from: 's0', to: 's39' };
  const out = M.arrange(els, Object.keys(els), 'TB', (id) => ({ x: els[id].x, y: els[id].y, w: els[id].w, h: els[id].h }));
  for (const f of Object.values(out)) if (f.points) assert.ok(f.points.length <= 50);
});

test('mermaid: many long edges neither blow the stack nor take long; past the dummy cap they route without waypoints', () => {
  const lines = ['flowchart TD', ...Array.from({ length: 499 }, (_, i) => `a${i} --> a${i + 1}`), ...Array.from({ length: 1000 }, (_, i) => `a${i % 10} --> a${490 + (i % 10)}`)];
  const t0 = Date.now();
  const { items } = plainM(M.build(M.parse(lines.join('\n'))));
  assert.ok(Date.now() - t0 < 8000, `${Date.now() - t0} ms`);
  assert.equal(arrows(items).length, 1499);
  for (const a of arrows(items)) if (a.el.points) assert.ok(a.el.points.length <= 50);
});

test('mermaid: an unexpected failure in Sắp xếp toasts instead of throwing', () => {
  const env = board({ a: { type: 'shape', x: 0, y: 0, w: 50, h: 50 }, b: { type: 'shape', x: 300, y: 300, w: 50, h: 50 }, e: { type: 'arrow', from: 'a', to: 'b' } });
  env.api.patchOp = () => { throw new Error('boom'); };
  byLabel(env, 'Sắp xếp').fire('click');
  assert.doesNotThrow(() => byLabel(env, 'Sắp xếp từ trên xuống').fire('click'));
  assert.ok(toasts(env).some((t) => /Không sắp xếp được/.test(t)), toasts(env).join('|'));
});

test('mermaid: the size pre-check counts what the board already holds against the page limit', () => {
  const big = Object.fromEntries(Array.from({ length: 22 }, (_, i) => [`img${i}`, { type: 'image', x: i * 10, y: 0, w: 10, h: 10, src: 'data:image/webp;base64,' + 'A'.repeat(199000) }]));
  const env = board(big);
  assert.equal(paste(env, 'flowchart TD\nA --> B'), true);
  assert.equal(Object.keys(els(env)).length, 22);
  assert.ok(toasts(env).some((t) => /quá lớn/.test(t)), toasts(env).join('|'));
  const small = board({ img: big.img0 });
  paste(small, 'flowchart TD\nA --> B');
  assert.equal(Object.keys(els(small)).length, 4);
});

test('mermaid: an import saves a checkpoint before its ops are sent', async () => {
  let release;
  const gate = new Promise((r) => { release = r; });
  const env = bootBoard([PARSE, SRC, GRAB], {
    fetch: async (url) => {
      if (url.endsWith('/_live/checkpoint')) await gate;
      return { ok: true, status: url.endsWith('/_live/checkpoint') ? 204 : 200, json: async () => ({}) };
    },
  });
  hello(env, {});
  env.window.api.setView({ x: 0, y: 0, z: 1 });
  assert.equal(paste(env, 'flowchart LR\nA-->B'), true);
  const sent = () => env.posts.map((p) => p.url.split('/_live/')[1]).filter((u) => u !== 'presence');
  await env.tick(1000);
  assert.deepEqual(sent(), ['checkpoint']);
  release();
  await env.tick(1000);
  await env.tick(1000);
  assert.deepEqual(sent(), ['checkpoint', 'ops']);
});
