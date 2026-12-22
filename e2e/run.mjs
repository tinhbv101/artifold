import { mkdirSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { ADMIN, Journey, startStack } from './stack.mjs';

const here = dirname(fileURLToPath(import.meta.url)), out = join(here, 'out');
const LIMIT = 60000;

async function load(filter) {
  const all = [];
  for (const file of readdirSync(join(here, 'journeys')).filter((f) => f.endsWith('.mjs')).sort()) {
    all.push(...(await import(join(here, 'journeys', file))).default);
  }
  all.forEach((j) => { j.slug = j.name.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '').slice(0, 50); });
  const twins = all.filter((j, i) => all.findIndex((k) => k.slug === j.slug) !== i);
  if (twins.length) throw new Error(`two journeys share a name: ${twins.map((j) => j.name).join(', ')}`);
  return filter ? all.filter((j) => filter.toLowerCase().split('|').some((part) => j.name.toLowerCase().includes(part))) : all;
}

const accounts = (journeys) => [{ email: ADMIN, name: 'Quản trị' }, ...journeys.flatMap((j) => Object.entries(j.people)
  .map(([who, p]) => ({ email: `${who}.${j.slug}@example.test`, ...(typeof p === 'string' ? { name: p } : p) })))];

async function attempt(stack, journey) {
  const t = new Journey(stack, journey.slug), logAt = stack.log.length;
  let timer, failure;
  try {
    const late = new Promise((_, no) => { timer = setTimeout(() => no(new Error(`took longer than ${LIMIT / 1000} s`)), LIMIT); });
    await Promise.race([journey.run(t), late]);
  } catch (err) { failure = err; }
  clearTimeout(timer);
  const thrown = t.pages.flatMap((p) => p.errors.map((e) => `${p.who}: ${e}`));
  if (thrown.length) failure = new Error(`uncaught page error: ${thrown[0]}${failure ? `\n${failure.message}` : ''}`, { cause: failure });
  if (failure) await evidence(t, failure, thrown, stack.log.slice(logAt));
  await Promise.all(t.pages.map((p) => p.close()));
  return failure;
}

async function evidence(t, failure, thrown, serverLog) {
  mkdirSync(out, { recursive: true });
  for (const [i, page] of t.pages.entries()) await page.shot(join(out, `${t.slug}-${i + 1}-${page.who.replace(/\W+/g, '-')}.png`)).catch(() => {});
  const consoles = t.pages.map((p) => `== console: ${p.who}\n${p.console.join('\n')}`).join('\n');
  writeFileSync(join(out, `${t.slug}.log`), `${failure.stack}\n${failure.cause?.stack ?? ''}\n== page errors\n${thrown.join('\n')}\n${consoles}\n== server\n${serverLog}`);
}

const journeys = await load(process.argv.slice(2).join(' '));
if (!journeys.length) throw new Error('no journey has that name');
rmSync(out, { recursive: true, force: true });
const began = Date.now(), stack = await startStack(accounts(journeys));
for (const signal of ['SIGINT', 'SIGTERM']) process.once(signal, () => stack.close().finally(() => process.exit(130)));
const failed = [];
try {
  for (const journey of journeys) {
    const at = Date.now(), failure = await attempt(stack, journey);
    console.log(`${failure ? '✗' : '✓'} ${journey.name} (${((Date.now() - at) / 1000).toFixed(1)} s)`);
    if (failure) {
      failed.push(journey.name);
      console.log(`    ${failure.message.replaceAll('\n', '\n    ')}`);
    }
  }
} finally {
  await stack.close();
}
console.log(`${journeys.length - failed.length} of ${journeys.length} journeys passed in ${((Date.now() - began) / 1000).toFixed(0)} s`);
if (failed.length) {
  console.log(`screenshots and console output: ${out}`);
  process.exitCode = 1;
}
