import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { bootBoard, hello, moduleSrc } from './testdata/whiteboard.mjs';

const dir = new URL('../templates/seeds/', import.meta.url);
const AREAS = ['shapes', 'lines', 'stencils', 'connectors', 'records', 'layout'];
const seeds = readdirSync(dir).filter((f) => f.endsWith('.json'))
  .map((f) => [f, JSON.parse(readFileSync(new URL(f, dir), 'utf8'))])
  .filter(([, s]) => s.elements);

test('templates: there are five whiteboard seeds', () => {
  assert.equal(seeds.length, 5);
});

for (const [file, seed] of seeds) {
  test(`templates: ${file} draws every element with all diagram modules`, () => {
    const env = bootBoard(AREAS.map(moduleSrc));
    hello(env, seed.elements, undefined, { snapshot: [
      { coll: 'meta', id: 'board', data: seed.meta },
      ...Object.entries(seed.elements).map(([id, data]) => ({ coll: 'elements', id, data })),
    ] });
    for (const id of Object.keys(seed.elements)) assert.ok(env.board.nodes.get(id), `${file}: ${id} not drawn`);
  });
}
