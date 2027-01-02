<template>
  <v-container class="pa-0">
    <v-alert v-if="error" type="error" variant="tonal" class="mb-4 plain">{{ error }}</v-alert>
    <v-alert v-if="status?.problem" type="warning" variant="tonal" class="mb-4 plain">{{ status.problem }}</v-alert>

    <v-card class="mb-4">
      <v-card-title class="text-wrap">{{ config.displayName }}</v-card-title>
      <v-card-text>
        <p class="mb-2">
          If your router can do dynamic DNS, set it up there: it learns of a new address first. Use this page when it cannot.
        </p>
        <p class="mb-2">
          It does not help behind carrier-grade NAT, where your provider shares one public address among customers: the name
          then leads to the provider, not to you. To find out, compare the public address under “Check” with the address your
          router shows for its internet side; if they differ, ask your provider for a public address.
        </p>
        <p class="text-medium-emphasis">
          The updating is done by <a :href="upstream" target="_blank" rel="noopener noreferrer">ddns-updater</a> by Quentin McGaw and
          contributors (MIT licence), carried unchanged. This page configures it, runs it without its own web page, and watches it.
        </p>
      </v-card-text>
    </v-card>

    <v-card v-if="status && names.length" class="mb-4">
      <v-card-title class="text-wrap">Names</v-card-title>
      <v-card-text class="text-break">
        <ul class="legend" aria-label="What the icons mean">
          <li v-for="l in legend" :key="l.color"><v-icon :icon="l.icon" :style="{ color: `color-mix(in srgb, rgb(var(--v-theme-${l.color})) 65%, rgb(var(--v-theme-on-surface)))` }" size="18" />{{ l.word }}</li>
        </ul>
        <div v-for="n in names" :key="`${n.entry}-${n.name}`" class="name-row">
          <div class="d-flex flex-wrap align-center ga-2">
            <strong>{{ n.name }}</strong>
            <State :icon="LOOKS[label(n).color].icon" :color="label(n).color" :word="label(n).text"
              :tip="`${LOOKS[label(n).color].word}: ${label(n).reason || LOOKS[label(n).color].means}`" />
          </div>
          <dl class="facts">
            <dt>Address sent</dt><dd>{{ n.sent || 'none' }}</dd>
            <dt>Address in DNS</dt><dd>{{ n.holds || 'none' }}</dd>
            <dt>Last change</dt><dd>{{ when(n.changed) }}</dd>
            <dt>Last success</dt><dd>{{ when(n.success) }}</dd>
          </dl>
          <v-alert v-if="n.undelivered" type="warning" variant="tonal" density="compact" class="mt-1 plain">
            Notification not delivered: MOS did not take the message about this name. It is tried again after a minute,
            then at growing gaps up to an hour.
          </v-alert>
          <v-alert v-if="n.warning" type="warning" variant="tonal" density="compact" class="mt-1 plain">{{ n.warning }}</v-alert>
          <v-alert v-if="n.words || n.stopped" type="error" variant="tonal" density="compact" class="mt-1 plain">
            <div>{{ n.stopped ? 'Updating is stopped until you change the settings of this name, or press Try again.' : 'The last try failed; it is tried again.' }} {{ n.words }}</div>
            <div v-if="n.error" class="text-caption">ddns-updater said: {{ n.error }}</div>
            <v-btn v-if="n.stopped" size="small" variant="outlined" class="mt-2" :disabled="!!busy" @click="act('retry', String(n.entry), status.rev)">Try again</v-btn>
          </v-alert>
        </div>
        <div class="d-flex flex-wrap align-center ga-2 mt-3">
          <v-btn variant="tonal" :loading="busy === 'check'" :disabled="!!busy" @click="check">Check</v-btn>
          <Help text="Asks your address service for the public address and looks each name up, then says what would be sent. Sends nothing to your provider and changes nothing." />
          <v-btn variant="tonal" :loading="busy === 'now'" :disabled="!!busy || !settingsOn" @click="act('now')">Update now</v-btn>
          <Help text="Starts ddns-updater anew, which looks at every name at once. It sends only where the name does not already hold the address." />
        </div>
        <v-alert v-for="v in verdicts" :key="`${v.name}-${v.family}`" :type="v.warning ? 'warning' : 'info'" variant="tonal" density="compact" class="mt-2 plain">
          <strong>{{ v.name }}</strong>: {{ v.would }}.
          <div class="text-caption">Public address {{ v.public || 'unknown' }}<span v-if="v.asked">, told by {{ v.asked }}</span>; in DNS {{ v.holds || 'none' }}.</div>
        </v-alert>
      </v-card-text>
    </v-card>

    <!-- inert during a save: what is typed then would be lost when the form is read anew. -->
    <v-card v-if="form" class="mb-4" :inert="busy === 'save'">
      <v-card-title class="text-wrap">Settings</v-card-title>
      <v-card-text>
        <Field label="Keep the names up to date" note="Off stops ddns-updater; nothing is sent. The records at your provider stay as they are.">
          <v-switch v-model="form.options.enabled" color="primary" aria-label="Keep the names up to date" hide-details density="compact" @update:model-value="edited = true" />
        </Field>

        <div v-for="(e, i) in form.entries" :key="e.key" class="entry">
          <div class="d-flex flex-wrap align-center justify-space-between ga-2">
            <h3 class="text-subtitle-1">{{ e.values.domain || `New name ${i + 1}` }}</h3>
            <v-btn size="small" variant="text" color="error" @click="remove(i)">Remove</v-btn>
          </div>
          <Field label="Provider" note="The service that holds the DNS record. Type to search. Not in the list? Choose “Other service”, for any that gives an address to call with curl or wget.">
            <v-autocomplete v-model="e.values.provider" :items="choices" aria-label="Provider" density="compact" hide-details @update:model-value="edited = true" />
          </Field>
          <Field label="Full name" note="The name to keep pointing here, ex. home.example.org. Several of one zone: separate with commas.">
            <v-text-field v-model="e.values.domain" aria-label="Full name" density="compact" hide-details @update:model-value="edited = true" />
          </Field>
          <Field label="Address family" note="IPv4 is what most places can reach. For IPv6 add a second entry. “Either” sends whichever is found first.">
            <v-select v-model="e.values.ip_version" :items="families" aria-label="Address family" density="compact" hide-details @update:model-value="edited = true" />
          </Field>
          <Field v-if="e.values.ip_version !== 'ipv4'" label="IPv6 ending" note="Optional: the fixed last part of this server's IPv6 address, so that a temporary address is not published. ex. ::1a2b:3c4d/64. Empty sends the address found.">
            <v-text-field v-model="e.values.ipv6_suffix" aria-label="IPv6 ending" density="compact" hide-details @update:model-value="edited = true" />
          </Field>
          <Field v-for="f in shownFields(table, e)" :key="`${e.values.provider}-${f.key}`" :label="f.label" :note="fieldNote(f, e)">
            <v-switch v-if="f.type === 'bool'" v-model="e.values[f.key]" color="primary" :aria-label="f.label" hide-details density="compact" @update:model-value="edited = true" />
            <v-textarea v-else-if="f.type === 'json'" v-model="e.values[f.key]" :aria-label="f.label" :placeholder="placeholder(f, e)" rows="3" density="compact" hide-details autocomplete="off" @update:model-value="edited = true" />
            <v-text-field v-else v-model="e.values[f.key]" :aria-label="f.label" :type="f.type === 'secret' ? 'password' : f.type === 'number' ? 'number' : 'text'"
              :autocomplete="f.type === 'secret' ? 'new-password' : 'off'" :placeholder="placeholder(f, e)" :persistent-placeholder="!!placeholder(f, e)" density="compact" hide-details @update:model-value="edited = true" />
          </Field>
          <p v-if="docOf(e.values.provider)" class="mt-2 text-body-2">
            <a :href="docOf(e.values.provider)" target="_blank" rel="noopener noreferrer">{{ guideName(e.values.provider) }}</a>
          </p>
        </div>
        <v-btn class="mt-3" variant="tonal" prepend-icon="mdi-plus" @click="add">Add a name</v-btn>

        <h3 class="text-subtitle-1 mt-6">How the public address is found</h3>
        <p class="text-body-2 text-medium-emphasis">
          A server behind a router cannot see its public address itself, so someone outside is asked. Whoever is asked learns
          your address and when you asked. Reading it from the router is not something ddns-updater can do.
        </p>
        <Field label="Ask" note="Web services over https, or DNS over TLS (encrypted name lookups). With DNS, ddns-updater asks both Cloudflare and OpenDNS whatever is chosen, and “Check” asks OpenDNS.">
          <v-select v-model="form.options.source" :items="sources" aria-label="Ask" density="compact" hide-details @update:model-value="edited = true" />
        </Field>
        <template v-if="form.options.source === 'web'">
          <Field label="For IPv4" note="Taken in turn. Fewer means fewer who see your address; two keeps it working when one is down. Your own: url:https://ip.example.org">
            <v-combobox v-model="form.options.v4" :items="services" multiple chips closable-chips aria-label="Address services for IPv4" density="compact" hide-details @update:model-value="edited = true" />
          </Field>
          <Field label="For IPv6" note="The same for IPv6 names. ex. ipify, icanhazip.">
            <v-combobox v-model="form.options.v6" :items="services" multiple chips closable-chips aria-label="Address services for IPv6" density="compact" hide-details @update:model-value="edited = true" />
          </Field>
        </template>
        <Field label="Check every (minutes)" note="How often the public address is compared with the name. 1 to 1440; 10 suits a home line.">
          <v-text-field v-model="form.options.interval" type="number" min="1" max="1440" aria-label="Check every (minutes)" density="compact" hide-details @update:model-value="edited = true" />
        </Field>

        <div class="d-flex flex-wrap align-center ga-3 mt-4">
          <v-btn color="primary" :loading="busy === 'save'" :disabled="!edited || !!invalid || !!busy" @click="apply">Save and apply</v-btn>
          <v-btn v-if="edited" variant="text" @click="discard">Discard changes</v-btn>
          <span v-if="edited && invalid" class="text-error">{{ invalid }}</span>
          <span v-else-if="edited" class="text-medium-emphasis">Changes are not saved yet.</span>
        </div>
        <!-- Here too: the box at the top of the page is out of sight from this button. -->
        <v-alert v-if="error && edited" type="error" variant="tonal" density="compact" class="mt-3 plain">{{ error }}</v-alert>
      </v-card-text>
    </v-card>

    <v-expansion-panels v-if="form" class="mb-4" :inert="busy === 'save'">
      <v-expansion-panel title="What it does by itself">
        <v-expansion-panel-text>
          <ul class="pl-4">
            <li>
              Each time it starts (at boot, after a change of settings, on “Update now”) ddns-updater asks for the front page of
              https://github.com, to see that the server can reach the internet; a failure is only a warning in its log. GitHub
              learns your public address, the time, and that a program written in Go asked. No name and no token is sent. It has
              no setting to switch this off.
            </li>
            <li>Every interval it asks for the public address, looks each name up, and sends only where they differ.</li>
            <li>After a change it leaves that name alone for 5 minutes. After an “abuse” answer it pauses an hour.</li>
            <li>After other failures it tries again at the next interval.</li>
            <li>This plugin adds: a refused name or password stops that name until you change it (five failures, where the answer is unclear), with one message through MOS.</li>
            <li>Tokens and passwords are kept on the MOS stick as plain text, because its FAT file system knows no permissions: whoever holds the stick can read them. Use tokens that can change only one zone.</li>
          </ul>
        </v-expansion-panel-text>
      </v-expansion-panel>
      <v-expansion-panel title="Take over a config.json of ddns-updater">
        <v-expansion-panel-text>
          <p class="mb-2">
            If you run ddns-updater already, ex. as a container, paste its config.json. It is stored as it is and replaces the
            names above. Stop the container afterwards, so that two do not update the same names.
          </p>
          <v-textarea v-model="imported" label="config.json" rows="6" autocomplete="off" spellcheck="false" hide-details />
          <v-btn class="mt-3" color="primary" :disabled="!imported.trim() || !!busy" @click="takeOver">Replace with this file</v-btn>
        </v-expansion-panel-text>
      </v-expansion-panel>
      <v-expansion-panel title="Log of ddns-updater">
        <v-expansion-panel-text>
          <p class="mb-2 text-medium-emphasis">The last lines, held in memory. Tokens and passwords are replaced by ***.</p>
          <pre class="log">{{ (status?.log || []).join('\n') || 'Nothing yet.' }}</pre>
        </v-expansion-panel-text>
      </v-expansion-panel>
    </v-expansion-panels>
  </v-container>
</template>

<script setup>
import { computed, onMounted, onUnmounted, ref } from 'vue';
import table from '../../providers.json';
import config from '../plugin.config.js';
import { ddns, save } from './api.js';
import Field from './Field.vue';
import Help from './Help.vue';
import State from './State.vue';
import { session } from './session.js';
import { fieldNote, placeholder, problem, shownFields, standing, when } from './view.js';

const upstream = 'https://github.com/qdm12/ddns-updater';
const services = ['ipify', 'icanhazip', 'ident', 'nnev', 'wtfismyip', 'seeip', 'ipleak'];
const choices = table.map((p) => ({ title: p.name, value: p.id }));
const families = [{ title: 'IPv4', value: 'ipv4' }, { title: 'IPv6', value: 'ipv6' }, { title: 'Either', value: 'ipv4 or ipv6' }];
const sources = [{ title: 'Web services', value: 'web' }, { title: 'DNS over TLS', value: 'dns' }];

const status = ref(null);
const form = ref(null); // null until read: nothing can be saved over unread settings
const edited = ref(false);
const busy = ref('');
const error = ref('');
const verdicts = ref([]);
const imported = ref('');
let timer;
let gone = false;
const { load, discard, apply, takeOver, check, act, add, poll: look } = session({ status, form, edited, busy, error, verdicts, imported }, { ddns, save, table });

const label = (n) => {
  const family = status.value.entries[n.entry].values.ip_version || 'ipv4 or ipv6';
  const { proxied } = status.value.entries[n.entry].values;
  return standing({ ...n, proxied }, status.value.running, verdicts.value.find((v) => v.name === n.name && v.family === family));
};
const LOOKS = {
  error: { color: 'error', word: 'Failing', icon: 'mdi-alert-circle', means: 'the name is not being updated. The row says why.' },
  warning: { color: 'warning', word: 'Needs a look', icon: 'mdi-alert-circle', means: 'the name is not yet known to lead here. The row shows what was sent and what DNS holds.' },
  info: { color: 'info', word: 'Waiting', icon: 'mdi-information', means: 'no address has been sent for this name yet.' },
  success: { color: 'success', word: 'Fine', icon: 'mdi-check-circle', means: 'the name is up to date.' },
};
// Only the states that are in the list, the worst first.
const legend = computed(() => Object.values(LOOKS).filter((l) => names.value.some((n) => label(n).color === l.color)));
const names = computed(() => (status.value?.entries || []).flatMap((e, entry) => e.names.map((n) => ({ ...n, entry }))));
const settingsOn = computed(() => status.value?.options.enabled && names.value.length > 0);
const invalid = computed(() => {
  for (const [i, e] of form.value.entries.entries()) {
    const why = problem(e, table);
    if (why) return `${e.values.domain || `New name ${i + 1}`}: ${why}`;
  }
  const n = Number(form.value.options.interval);
  return Number.isInteger(n) && n >= 1 && n <= 1440 ? '' : 'Check every (minutes) is a number from 1 to 1440.';
});

const guideName = (id) => (table.find((x) => x.id === id)?.guide ? 'The service\'s own guide' : 'ddns-updater\'s guide for this provider');
const docOf = (id) => {
  const p = table.find((x) => x.id === id);
  return p ? p.guide || `${upstream}/blob/v2.10.0/docs/${p.doc}.md` : '';
};

const remove = (i) => { form.value.entries.splice(i, 1); edited.value = true; };

// The state is read anew every few seconds while the page is looked at.
async function poll() {
  if (!document.hidden) await look();
  if (!gone) timer = setTimeout(poll, 10000);
}
onMounted(poll);
onUnmounted(() => { gone = true; clearTimeout(timer); });
</script>

<style scoped>
.name-row { padding: 8px 4px; border-bottom: 1px solid rgba(var(--v-border-color), var(--v-border-opacity)); }
/* Every second name has a shade of its own. */
.name-row:where(:nth-child(even of .name-row)) { background: rgba(var(--v-theme-on-surface), 0.04); }
.legend { display: flex; flex-wrap: wrap; gap: 4px 16px; list-style: none; padding: 0; margin: 0 0 8px; font-size: 0.8125rem; }
.legend li { display: inline-flex; align-items: center; gap: 4px; }
/* The alert's colour is on its icon and ground; its words keep the normal text colour. */
.plain :deep(.v-alert__content) { color: rgb(var(--v-theme-on-surface)); }
.plain :deep(.v-btn) { color: rgb(var(--v-theme-on-surface)); }
/* The box of a stored secret says so there, so those words must be readable. */
:deep(input::placeholder), :deep(textarea::placeholder) { color: rgba(var(--v-theme-on-surface), 0.7); opacity: 1; }
.facts { display: grid; grid-template-columns: max-content minmax(0, 1fr); gap: 2px 16px; margin-top: 4px; }
.facts dt { font-size: 0.8125rem; opacity: var(--v-medium-emphasis-opacity); }
.facts dd { margin: 0; }
.entry { margin-top: 20px; }
[inert] { opacity: 0.6; }
.log { white-space: pre-wrap; word-break: break-all; font-size: 0.75rem; max-height: 20rem; overflow: auto; }
a { color: inherit; text-decoration: underline; }  /* the theme green is too dim on dark */
</style>
