import { test } from 'node:test';
import assert from 'node:assert/strict';
import { save } from '../src/api.js';

// MOS as far as a save goes: a query runs the program, createfile refuses a file that exists.
function mos(existing) {
  const calls = [];
  globalThis.localStorage = { getItem: () => 'token' };
  globalThis.fetch = async (url, init) => {
    const body = JSON.parse(init.body);
    calls.push([url, body]);
    const answer = (status, data) => ({ ok: status < 300, status, statusText: 'Error', json: async () => data });
    if (url.endsWith('/mos/createfile')) {
      return existing ? answer(400, { error: `File already exists: ${body.path}` }) : answer(200, { success: true });
    }
    return answer(200, { output: body.args[0] === 'prepare' ? { path: '/run/mos-ddns/handed-1/settings.json' } : { ok: true } });
  };
  return calls;
}

test('a save MOS refuses says what MOS said, and applies nothing', async () => {
  const calls = mos(true);
  await assert.rejects(save({}), /MOS did not take the settings: File already exists/);
  assert.ok(!calls.some(([, b]) => b.args?.[0] === 'apply'));
});

test('a save applies the file it prepared', async () => {
  const calls = mos(false);
  await save({ options: {} });
  assert.deepEqual(calls.at(-1)[1].args, ['apply', '/run/mos-ddns/handed-1/settings.json']);
});
