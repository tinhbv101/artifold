import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { boot } from './testdata/fakedom.mjs';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const SRCS = ['unsent@1.js', 'live@1.js', 'design-comments@1.js', 'sheet-engine@1.js', 'tasks-edit@1.js', 'tasks@1.js'].map(read);
const walk = (n) => [n, ...[...(n.children || [])].flatMap(walk)];

function page({ canEdit = true, assignees } = {}) {
  const e = boot(SRCS, 'tasks', {}), sent = [], parent = { postMessage: (m) => sent.push(m) };
  e.context.Date = Date;
  e.window.parent = parent;
  e.streams[0].emit('hello', { seq: 1, me: { id: 1, name: 'An', canEdit, client: 'c1' }, liveToken: 'tok', snapshot: [{ coll: 'columns', id: 'c', data: { title: 'Cột', at: 'a0' } }, { coll: 'cards', id: 'k', data: { column: 'c', title: 'Việc', at: 'a0', assignees } }] });
  const say = (data, source = parent) => e.emit('message', { source, data });
  e.window.TasksUI.openCard('k');
  return { sent, say, button: () => walk(e.root).find((n) => n.textContent === 'Ghi giờ') };
}

test('the button waits for a shell that knows it, and asks that shell to open the dialog', () => {
  const p = page();
  assert.equal(p.button(), undefined, 'an old shell has no dialog');
  p.say({ k: 'hours-ready', edit: true }, {});
  assert.equal(p.button(), undefined, 'only the shell may say so');
  p.say({ k: 'hours-ready', edit: true });
  p.button().fire('click', { target: p.button() });
  assert.deepEqual(JSON.parse(JSON.stringify(p.sent.filter((m) => m.k === 'hours'))), [{ k: 'hours', id: 'k' }]);
});

test('a locked board and a card given to a viewer have the button, other cards of a viewer do not', () => {
  for (const [name, card, edit, want] of [
    ['an editor of a locked board', { canEdit: false }, true, true],
    ['an assignee who may only view', { canEdit: false, assignees: [1, 2] }, false, true],
    ['a viewer', { canEdit: false, assignees: [2] }, false, false],
    ['nobody in charge', { canEdit: false }, false, false],
  ]) {
    const p = page(card);
    p.say({ k: 'hours-ready', edit });
    assert.equal(Boolean(p.button()), want, name);
  }
});
