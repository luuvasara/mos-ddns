import { test } from 'node:test';
import assert from 'node:assert/strict';
import { session } from '../src/session.js';

const box = (value) => ({ value });
const stored = (rev, domain = 'a.example.org') => ({ rev, options: { interval: 10 }, entries: [{ values: { provider: 'desec', domain }, secrets: { token: '' }, names: [] }] });

// The program as far as the page sees it: each status question is answered when the check says.
function setup() {
  const page = { status: box(null), form: box(null), edited: box(false), busy: box(''), error: box(''), verdicts: box([]), imported: box('') };
  const waiting = [];
  const saves = [];
  let onSave = async () => {};
  const api = {
    ddns: (cmd) => (cmd === 'status' ? new Promise((resolve, reject) => waiting.push({ resolve, reject })) : Promise.resolve({ names: [] })),
    save: async (s) => { saves.push(s); await onSave(); },
    table: [{ id: 'desec', fields: [{ key: 'token', type: 'secret' }] }],
  };
  const tick = () => new Promise((r) => setImmediate(r));
  const answer = async (s) => { await tick(); waiting.shift().resolve(s); await tick(); };
  return { page, s: session(page, api), waiting, saves, answer, tick, saving: (f) => { onSave = f; } };
}

async function filled() {
  const x = setup();
  const p = x.s.load();
  await x.answer(stored('1'));
  await p;
  return x;
}

test('an answer that a later one has overtaken is dropped', async () => {
  const x = await filled();
  const early = x.s.poll();
  const late = x.s.load();
  await x.tick();
  const [first, second] = x.waiting.splice(0);
  second.resolve(stored('2', 'new.example.org'));
  await late;
  first.resolve(stored('1'));
  await early;
  assert.equal(x.page.status.value.rev, '2');
  assert.equal(x.page.form.value.entries[0].values.domain, 'new.example.org');
});

test('a look in the background leaves the form as it is while nothing changed', async () => {
  const x = await filled();
  const { form } = x.page;
  const { key } = form.value.entries[0];
  const p = x.s.poll();
  await x.answer(stored('1'));
  await p;
  assert.equal(form.value.entries[0].key, key);
});

test('a save names the list the form was made from', async () => {
  const x = await filled();
  x.page.edited.value = true;
  const p = x.s.poll();
  await x.answer(stored('2')); // changed elsewhere while this one is being edited
  await p;
  const a = x.s.apply();
  await x.answer(stored('2'));
  await a;
  assert.equal(x.saves[0].rev, '1');
});

test('after a save the form shows what was stored, also when that is what it was', async () => {
  const x = await filled();
  x.page.form.value.entries[0].values.domain = ' a.example.org ';
  x.page.edited.value = true;
  const a = x.s.apply();
  await x.answer(stored('1'));
  await a;
  assert.equal(x.page.form.value.entries[0].values.domain, 'a.example.org');
  assert.equal(x.page.edited.value, false);
});

test('a refused save stays said through the looks that follow', async () => {
  const x = await filled();
  x.page.edited.value = true;
  x.saving(async () => { throw new Error('what is stored has changed'); });
  const a = x.s.apply();
  await x.answer(stored('2'));
  await a;
  const p = x.s.poll();
  await x.answer(stored('2'));
  await p;
  assert.equal(x.page.error.value, 'what is stored has changed');
  assert.equal(x.page.edited.value, true);
  x.s.discard();
  assert.equal(x.page.error.value, '');
  assert.equal(x.page.form.value.rev, '2');
});

test('an error of a look goes with the next good one', async () => {
  const x = await filled();
  const p = x.s.poll();
  await x.tick();
  x.waiting.shift().reject(new Error('no answer'));
  await p;
  assert.equal(x.page.error.value, 'no answer');
  const q = x.s.poll();
  await x.answer(stored('1'));
  await q;
  assert.equal(x.page.error.value, '');
});
