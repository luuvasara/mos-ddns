import { test } from 'node:test';
import assert from 'node:assert/strict';
import { fieldsOf, shownFields, fieldNote, toForm, fromForm, problem, standing, when, placeholder } from '../src/view.js';

const table = [
  { id: 'desec', name: 'deSEC', fields: [{ key: 'token', type: 'secret', label: 'Token', required: true }] },
  { id: 'cloudflare', name: 'Cloudflare', fields: [
    { key: 'zone_identifier', type: 'text', label: 'Zone ID', required: true },
    { key: 'proxied', type: 'bool', label: 'Proxied' },
    { key: 'ttl', type: 'number', label: 'TTL', required: true, default: 1 }] },
];

test('only the fields of the provider', () => {
  assert.deepEqual(fieldsOf(table, 'desec').map((f) => f.key), ['token']);
  assert.deepEqual(fieldsOf(table, 'nothing'), []);
});

test('a secret never fills the form, and an empty one is sent as empty', () => {
  const form = toForm({ values: { provider: 'desec', domain: 'a.example.org' }, secrets: { token: 'mnop' } }, 0);
  assert.equal(form.values.token, undefined);
  assert.equal(fromForm(form, table).values.token, '');
  assert.equal(fromForm(form, table).orig, 0);
});

test('numbers are sent as numbers and defaults fill in', () => {
  const form = toForm(null, null);
  form.values.provider = 'cloudflare';
  form.values.domain = 'a.example.org';
  form.values.zone_identifier = 'z';
  const out = fromForm(form, table).values;
  assert.equal(out.ttl, 1);
  form.values.ttl = '300';
  assert.equal(fromForm(form, table).values.ttl, 300);
});

test('what is missing is said', () => {
  const form = toForm(null, null);
  assert.match(problem(form, table), /provider/);
  form.values.provider = 'desec';
  assert.match(problem(form, table), /name/);
  form.values.domain = 'a.example.org';
  assert.match(problem(form, table), /Token/);
  form.values.token = 'x';
  assert.equal(problem(form, table), '');
  delete form.values.token;
  form.secrets = { token: '' };
  form.was = 'desec';
  assert.equal(problem(form, table), '');
  form.was = 'cloudflare';
  assert.match(problem(form, table), /Token/);
});

test('standing of a name', () => {
  assert.equal(standing({ stopped: true }, true).text, 'stopped');
  assert.equal(standing({ words: 'x' }, true).text, 'failing');
  assert.equal(standing({ sent: '8.8.8.8', holds: '8.8.8.8' }, true).text, 'up to date');
  assert.equal(standing({ sent: '8.8.8.8', holds: '8.8.4.4' }, true).text, 'sent, DNS differs');
  assert.equal(standing({ sent: '' }, true).text, 'nothing sent yet');
  assert.equal(standing({ sent: '8.8.8.8', holds: '8.8.8.8' }, false).text, 'not running');
});

test('times and secrets in words', () => {
  assert.equal(when('0001-01-01T00:00:00Z'), 'never');
  assert.notEqual(when('2026-12-29T10:00:00Z'), 'never');
  const token = { key: 'token', type: 'secret' };
  const form = (secrets) => toForm({ values: { provider: 'desec' }, secrets }, 0);
  assert.equal(placeholder(token, form({ token: '7f3a' })), 'stored, ends in 7f3a');
  assert.equal(placeholder(token, form({ token: '' })), 'stored');
  assert.equal(placeholder(token, form({})), '');
});

test('an older spelling is shown only where in use, and notes are sentences', () => {
  const t = [{ id: 'dyn', fields: [{ key: 'password', type: 'secret', help: 'The key.', example: 'ex. abc' }, { key: 'client_key', type: 'secret', example: 'ex. empty' }] }];
  const form = toForm({ values: { provider: 'dyn' }, secrets: {} }, 0);
  assert.deepEqual(shownFields(t, form).map((f) => f.key), ['password']);
  form.secrets = { client_key: '' };
  assert.equal(shownFields(t, form).length, 2);
  form.secrets = { password: 'wxyz' };
  assert.equal(fieldNote(t[0].fields[0], form), 'The key. ex. abc. Leave empty to keep the stored value.');
});

test('a name out of reach is not just up to date', () => {
  const n = { sent: '8.8.8.8', holds: '8.8.8.8', reach: '' };
  assert.equal(standing(n, true).reason, '');
  const l = standing(n, true, { reach: 'shared address' });
  assert.equal(l.text, 'up to date, not reachable (shared address)');
  assert.equal(l.color, 'warning');
  assert.match(l.reason, /carrier-grade NAT/);
  assert.equal(standing({ ...n, reach: 'private address' }, true).text, 'up to date, not reachable (private address)');
  assert.equal(standing({ ...n, stopped: true }, true, { reach: 'shared address' }).color, 'error');
});

test('a name that is gone from DNS is not up to date', () => {
  assert.equal(standing({ sent: '8.8.8.8', holds: '' }, true).text, 'sent, not found in DNS');
  assert.equal(standing({ sent: '8.8.8.8', holds: 'could not be looked up' }, true).text, 'sent, name not looked up');
});

test('a proxied name leads elsewhere by design', () => {
  assert.equal(standing({ sent: '8.8.8.8', holds: '104.16.1.1', proxied: true }, true).text, 'up to date');
});
