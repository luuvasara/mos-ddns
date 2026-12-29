// What the page works out, apart from how it looks.

export const fieldsOf = (table, id) => table.find((p) => p.id === id)?.fields || [];

// What the page shows: an older spelling of a field only where it is in use.
export const shownFields = (table, form) =>
  fieldsOf(table, form.values.provider).filter((f) => f.example !== 'ex. empty' || form.values[f.key] || stored(form, f.key));

// A field's help and example, each closed as a sentence.
export const fieldNote = (f, form) => [f.help, f.example, placeholder(f, form) ? 'Leave empty to keep the stored value.' : '']
  .filter(Boolean).map((t) => (/[.!?]$/.test(t) ? t : `${t}.`)).join(' ');

// A stored entry as the form holds it. Secrets are not part of it: the program never sends them.
export function toForm(entry, orig) {
  return {
    orig, was: entry?.values.provider || '', secrets: { ...(entry?.secrets || {}) },
    values: { provider: '', domain: '', ip_version: 'ipv4', ...(entry?.values || {}) },
  };
}

export function fromForm(form, table) {
  const values = { ...form.values };
  for (const f of fieldsOf(table, values.provider)) {
    const v = values[f.key];
    if (f.type === 'number') {
      const n = v === '' || v === undefined || v === null ? f.default : Number(v);
      if (n === undefined) delete values[f.key];
      else values[f.key] = n;
    } else if (f.type === 'bool') values[f.key] = !!v;
    else if ((f.type === 'secret' || f.type === 'json') && v === undefined) values[f.key] = '';
  }
  return { orig: form.orig, values };
}

const stored = (form, key) => form.was === form.values.provider && key in (form.secrets || {});

export function problem(form, table) {
  if (!form.values.provider) return 'Choose a provider.';
  if (!form.values.domain) return 'Give the full name to keep, ex. home.example.org.';
  // Cloudflare's older sign-ins, kept from an imported file, stand in for the token.
  const older = (key) => key === 'token' && (stored(form, 'key') || stored(form, 'user_service_key'));
  for (const f of fieldsOf(table, form.values.provider)) {
    if (!f.required || f.type === 'bool' || f.default !== undefined) continue;
    if (!form.values[f.key] && !stored(form, f.key) && !older(f.key)) return `${f.label} is needed.`;
  }
  return '';
}

// What stands in the empty box of a stored secret. The program sends no ending of a short one.
export function placeholder(f, form) {
  if (f.type !== 'secret' && f.type !== 'json') return '';
  if (!stored(form, f.key)) return '';
  const tail = form.secrets[f.key];
  return tail ? `stored, ends in ${tail}` : 'stored';
}

export const when = (t) => (!t || t.startsWith('0001-') ? 'never' : new Date(t).toLocaleString());

const reasons = {
  'shared address': 'The public address is one of carrier-grade NAT: your provider shares it among customers, so a name leads to the provider and not to this server. Ask your provider for a public address.',
  'private address': 'The address found belongs to a local network, which nobody on the internet can reach. Check the address service, or a VPN or proxy in the way.',
  'no public address': 'The address found is one that is not used on the internet. Check the address service.',
};

// The label of a name. What the last check found stands beside what was sent: a name can
// hold the right address and still be out of reach.
export function standing(n, running, verdict) {
  const base = state(n, running);
  const reach = verdict?.reach || n.reach;
  if (!reach) return { ...base, reason: '' };
  return { text: `${base.text}, not reachable (${reach})`, color: base.color === 'error' ? 'error' : 'warning', reason: reasons[reach] };
}

function state(n, running) {
  if (n.stopped) return { text: 'stopped', color: 'error' };
  if (!running) return { text: 'not running', color: 'warning' };
  if (n.words) return { text: 'failing', color: 'error' };
  if (!n.sent) return { text: 'nothing sent yet', color: 'info' };
  if (n.holds === 'could not be looked up') return { text: 'sent, name not looked up', color: 'warning' };
  if (!n.holds) return { text: 'sent, not found in DNS', color: 'warning' };
  // A proxied name leads to Cloudflare, never to the address sent.
  if (!n.proxied && !n.holds.split(', ').includes(n.sent)) return { text: 'sent, DNS differs', color: 'warning' };
  return { text: 'up to date', color: 'success' };
}
