<img src="images/ddns.png" alt="Dynamic DNS icon" width="96" align="right">

# Dynamic DNS for MOS (DDNS updater)

DDNS (dynamic DNS) on a [MOS](https://github.com/mos-nas/mos-releases) NAS server: keeps a DNS name pointing at a
server whose public IP address changes. It is a page in MOS for
[ddns-updater](https://github.com/qdm12/ddns-updater) by Quentin McGaw and contributors
(MIT licence, [LICENSE.ddns-updater](LICENSE.ddns-updater)). The package carries their released program,
unchanged; this repository adds the settings page and a small helper around it.

## Why this plugin

Many home internet lines get a new public address now and then. The name you reach the server by then points at the old address, and you notice it when you are away and cannot get in. MOS 0.6.4 has no page for this; without one you run an updater in a container and write its settings file by hand.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/screenshot-1-dark.png">
  <img src="images/screenshot-1.png" alt="Dynamic DNS page: the names kept up to date, the address last sent, what the name holds now and when it last succeeded">
</picture>

*You see whether your name really points at your address, not only that an update was sent.*

**If your router can do dynamic DNS, set it up there**: it learns of a new address first.
DDNS does not help behind carrier-grade NAT, where your provider shares one public address among its customers.

## Install

In MOS, add the hub repository <https://github.com/luuvasara/mos-templates> and install "Dynamic DNS".

## What the page does

- Names to keep, with the provider, its account data, IPv4 or IPv6. Only the fields of the chosen provider are shown, each with an example.
- A service that is not in the list but gives an https address to call with curl or wget: choose "Other service: update address (curl, wget)".
- How the public address is found: web services over https or DNS over TLS. Whoever is asked learns your address.
  With DNS chosen, "Check" asks OpenDNS.
- State of each name: address sent, address in DNS, last change, last success, the last error in words.
- "Check" sends nothing to your provider and changes nothing. "Update now" looks at every name at once.
- An existing ddns-updater `config.json` can be pasted in as it is.
- A save made from a list that has been changed meanwhile, ex. in another tab, is refused.

## ClouDNS

Each A and AAAA record at ClouDNS has an address of its own, the Dynamic URL: [how to activate it](https://www.cloudns.net/wiki/article/364/).
Paste the address or the whole wget or curl command, and add one entry for each record. ddns-updater v2.10.0 has no ClouDNS
provider, so the plugin hands the entry to its provider for any update address.

- The address found is sent in `ip=`. Without it ClouDNS stores the address the call comes from, which behind a VPN is the one of the VPN.
- "Email from ClouDNS" adds `notify=1`: [an email for each change](https://www.cloudns.net/wiki/article/341/).
- "Update the failover check" adds `update_fo_main_ip=1`, for a record with an active [failover check](https://www.cloudns.net/wiki/article/271/).
- The free plan of ClouDNS keeps [one dynamic name](https://www.cloudns.net/dynamic-dns/) up to date.
- `proxy=1` is not needed, because the address is sent; it is left out of what you paste.

## What ddns-updater does by itself

- Each time it starts (at boot, after a change of settings, on "Update now") it asks for the front page of
  `https://github.com`, to see that the server can reach the internet; a failure is only a warning in its log.
  GitHub learns your public address, the time, and that a program written in Go asked. No name and no token
  is sent. ddns-updater v2.10.0 has no setting to switch this off, and the program is not patched.
- At each interval compares the public address with the name and sends only when they differ.
- Leaves a name alone for 5 minutes after a change, and pauses an hour after an "abuse" answer.
- Tries again at the next interval after other failures.
- With DNS as the source it asks both Cloudflare and OpenDNS.

The plugin adds: a refused name or password stops that name until you change it (five failures where the
answer is unclear), one message through MOS's notifications, and one when updating works again.
The same goes for what stops all updating: settings that cannot be read, or ddns-updater not starting or ending
by itself five times in a row. "Updating again" then comes after it has run for 10 minutes.
A message MOS does not take is kept on the stick and tried again after a minute, then at growing gaps up to an
hour; the page says "Notification not delivered" meanwhile, and a newer state of the same name replaces it.
ddns-updater's own web page, which asks for no sign-in, is switched off.

## Tokens

The page never shows a stored token again. Its box says that one is stored. Only for an API token or API key of at
least 20 characters it also shows the last four, never for a password, a secret or an update address. Tokens are not put on a command line, in the log or in API answers.

They are stored as plain text on the MOS stick. Its FAT file system knows no permissions, so **whoever holds
the stick can read them**. Use a token that can change only what it must, ex. for Cloudflare: DNS edit for one zone.

While it runs, ddns-updater has a user number of its own (64531, no account), cannot gain rights
(`no_new_privs`) and runs in a control group of its own, `/sys/fs/cgroup/mos-ddns`: stopping it ends every
process it started, and leaves Docker's and LXC's processes alone, whatever their user number. Its settings
belong to root; it can write one folder in memory, from which only its update history is read back, after checks.

## Uninstall

Removing the plugin in MOS deletes the names, tokens and history from the stick. The records at your provider stay as
they are.

## Limits

- The address cannot be read from your router (no UPnP or router API).
- Carrier-grade NAT cannot always be seen from outside: compare the address under "Check" with the one your router shows.
- Tried only against stand-ins for two services (the dyndns2 protocol of Dyn, and the Dynamic URL of ClouDNS), not against the real ones.

## Develop

`./test.sh` runs every test in containers. `./build.sh` makes the packages for amd64 and arm64.

## Licence

This repository: [GPL-2.0](LICENSE). ddns-updater: [MIT](LICENSE.ddns-updater).
