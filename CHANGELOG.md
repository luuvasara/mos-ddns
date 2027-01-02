# Changes

## 2027.102.1

- ClouDNS is in the list. Its Dynamic URL is pasted alone or with the wget or curl command around it, the address found is sent with it (`ip=`), and two switches turn on ClouDNS's own email for each change (`notify=1`) and the update of its failover check (`update_fo_main_ip=1`).
- The entry for a service that is not in the list is named after what such services give: an update address to call with curl or wget. It stands last, and its fields say what to put in and when to leave one empty. The whole command can be pasted, and a word for the address in it (`__MYIP__`, `%IP%`, `[IP]`, `<ipaddr>`) fills in the parameter names.
- The page shows the last four characters only of an API token or API key of 20 characters or more. Of a password, a secret or an update address it only says that one is stored.
- When nothing is updated at all (settings that cannot be read, ddns-updater not starting or ending again and again), one notification says why, and one when updating works again. Before, only the page and its log showed it.
- The page also says when that notification could not be delivered.

## 2027.101.1

- When the plugin is installed over itself or updated, the running supervisor and ddns-updater are replaced by the ones of the new version.
- The source no longer ships an unused empty settings file.
- The package takes its homepage, author and support link from the hub entry.

## 2026.1231.2

- The Plugins page shows a picture for the plugin instead of a one-colour symbol.

## 2026.1231.1

- The icon of a name's state says what it means on hover, focus and touch, and the list has a legend.
- Every second name is lightly shaded.

## 2026.1229.1

First version, with ddns-updater v2.10.0.

- A page for the names to keep: the chosen provider's own fields, IPv4 or IPv6, state and last error of each name.
- "Check" sends nothing to your provider; "Update now" looks at every name at once.
- An existing ddns-updater `config.json` can be pasted in.
- A refused name or password stops that name until you change it; one message through MOS's notifications.
