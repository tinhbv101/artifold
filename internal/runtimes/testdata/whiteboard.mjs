import { readFileSync } from 'node:fs';
import { boot } from './fakedom.mjs';

const read = (name) => readFileSync(new URL('../files/' + name, import.meta.url), 'utf8');

export const CORE_PARTS = ['model', 'geometry', 'draw', 'board', 'ui', 'gestures', 'live'];
export const BOOT = read('whiteboard@1.js');
export const coreSrc = (part) => read(`whiteboard-core-${part}@1.js`);
export const CORE = [BOOT, ...CORE_PARTS.map(coreSrc)].join('\n');
export const moduleSrc = (area) => read(`whiteboard-${area}@1.js`);
export const EDITOR = { id: 1, name: 'An', color: '#3a6ea5', canEdit: true, client: 'c1' };
export const VIEWER = { id: 0, name: '', canEdit: false, client: 'r1' };
export const plain = (v) => JSON.parse(JSON.stringify(v));

export function bootBoard(srcs = [], opts = {}) {
  const env = boot([CORE, ...srcs], 'board', opts);
  const wb = env.window.__wb;
  return { ...env, wb, board: wb.board };
}

export function hello(env, elements = {}, me = EDITOR, extra = {}) {
  const snapshot = Object.entries(elements).map(([id, data]) => ({ coll: 'elements', id, data }));
  env.streams.at(-1).emit('hello', { seq: 1, me, liveToken: 'tok', snapshot, ...extra });
}

const target = { closest: () => null };

export function drag(env, from, to, opts = {}) {
  const base = { pointerId: 1, pointerType: 'mouse', isPrimary: true, button: 0, target, preventDefault() {}, ...opts };
  env.root.fire('pointerdown', { ...base, clientX: from[0], clientY: from[1] });
  env.root.fire('pointermove', { ...base, clientX: to[0], clientY: to[1] });
  env.root.fire('pointerup', { ...base, type: 'pointerup', clientX: to[0], clientY: to[1] });
}

export function walk(node, fn) {
  fn(node);
  for (const c of node.children || []) walk(c, fn);
}
