// The calls the page makes. All of them are MOS's own API with the signed-in admin's token.
async function call(path, body) {
  const res = await fetch(`/api/v1${path}`, {
    method: body === undefined ? 'GET' : 'POST',
    headers: { Authorization: `Bearer ${localStorage.getItem('authToken')}`, 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const data = await res.json();
  if (!res.ok) throw new Error(data.error || res.statusText);
  return data;
}

// Runs a command of mos-ddns and returns its JSON answer.
export async function ddns(...args) {
  const answer = await call('/mos/plugins/query', { command: 'mos-ddns', args, timeout: 60, parse_json: true });
  if (answer.timed_out) throw new Error('No answer within 60 seconds.');
  const out = answer.output;
  if (out && typeof out === 'object') {
    if (out.error) throw new Error(out.error);
    return out;
  }
  throw new Error(String(out || 'The program gave no answer.').slice(0, 500));
}

// Settings hold tokens. They travel in the body of a request into a file only root
// reads, in memory, and the program takes them from there: never on a command line.
export async function save(settings) {
  const { path } = await ddns('prepare');
  try {
    await call('/mos/createfile', { path, content: JSON.stringify(settings), user: 'root', group: 'root', permissions: '600' });
  } catch (e) {
    throw new Error(`MOS did not take the settings: ${e.message}`);
  }
  await ddns('apply', path);
}
