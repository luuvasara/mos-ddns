// What the page holds and what changes it, apart from how it looks, so that the
// checks can run it. page holds boxes with a .value: status, form, edited, busy,
// error, verdicts and imported.
import { fromForm, toForm } from './view.js';

export function session(page, { ddns, save, table }) {
  let serial = 0;
  let asked = 0;
  let pollFailed = false;

  function fill() {
    const s = page.status.value;
    page.form.value = {
      rev: s.rev, // goes back with a save: an older list is refused
      options: JSON.parse(JSON.stringify(s.options)),
      entries: s.entries.map((e, i) => ({ key: (serial += 1), ...toForm(e, i) })),
    };
    page.edited.value = false;
  }

  // An answer that a later question has overtaken is dropped. The form is built
  // anew only when what is stored has changed: a new one takes the cursor away.
  async function load() {
    const mine = (asked += 1);
    const status = await ddns('status');
    if (mine !== asked) return;
    page.status.value = status;
    if (!page.edited.value && page.form.value?.rev !== status.rev) fill();
  }

  async function during(what, run) {
    asked += 1; // what was asked before this action is old now
    page.busy.value = what;
    page.error.value = '';
    pollFailed = false;
    try {
      await run();
    } catch (e) {
      page.error.value = e.message;
      // So that Discard changes has what is stored now; the first error is the one to show.
      await load().catch(() => {});
    } finally {
      page.busy.value = '';
    }
  }

  const options = () => ({ ...page.form.value.options, interval: Number(page.form.value.options.interval) });
  async function saved() {
    page.edited.value = false;
    page.form.value.rev = null; // show what was stored, ex. without a space at an end
    page.verdicts.value = [];
    await load();
  }

  return {
    load,
    discard: () => { page.error.value = ''; fill(); },
    apply: () => during('save', async () => {
      await save({ rev: page.form.value.rev, options: options(), entries: page.form.value.entries.map((e) => fromForm(e, table)) });
      await saved();
    }),
    takeOver: () => during('save', async () => {
      await save({ options: options(), import: page.imported.value });
      page.imported.value = '';
      await saved();
    }),
    check: () => during('check', async () => { page.verdicts.value = (await ddns('check')).names; }),
    act: (...args) => during(args[0], async () => { await ddns(...args); await load(); }),
    add: () => { page.form.value.entries.push({ key: (serial += 1), ...toForm(null, null) }); page.edited.value = true; },
    // A look in the background. It clears only an error it raised itself.
    async poll() {
      if (page.busy.value) return;
      try {
        await load();
        if (pollFailed) page.error.value = '';
        pollFailed = false;
      } catch (e) {
        page.error.value = e.message;
        pollFailed = true;
      }
    },
  };
}
