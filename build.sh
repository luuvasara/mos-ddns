#!/bin/sh
# Builds the plugin's .deb files in containers; the same commit gives the same bytes.
#   ./build.sh
# BUILD_HOST=user@host builds there over SSH; BUILD_WRAP goes before each command there, ex. a lock.
# Each package carries the released ddns-updater of versions.sh, checked against its checksum.
# Writes dist/ddns-VERSION-1+mos-plugin_ARCH.deb and its .md5, for amd64 and arm64.
set -eu
cd "$(dirname "$0")"
# shellcheck source=versions.sh
. ./versions.sh
limits="--memory=1500m --memory-swap=1500m"
# MOS drops a plugin at the next start unless its version is three numbers.
version=$(sed -n "s/^ *version: '\([0-9]*\.[0-9]*\.[0-9]*\)',$/\1/p" page/plugin.config.js)
[ -n "$version" ] || { echo "page/plugin.config.js needs a version N.N.N" >&2; exit 1; }
# The shown name is in page/plugin.config.js only; the program gets it from here.
title=$(sed -n "s/^ *displayName: '\([A-Za-z0-9 ]*\)',$/\1/p" page/plugin.config.js)
[ -n "$title" ] || { echo "page/plugin.config.js needs a displayName of letters, digits and spaces" >&2; exit 1; }
epoch=${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct)}
mkdir -p dist
tmp=$(mktemp -d "$PWD/dist/build.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

on() { # a command, here or on the build host
	if [ -n "${BUILD_HOST:-}" ]; then ssh -o BatchMode=yes "$BUILD_HOST" "${BUILD_WRAP:-} $1"; else sh -c "$1"; fi
}

# Each archive is made first: in a pipe a failed tar would go unnoticed.
tar -cf "$tmp/page-src.tar" providers.json plugins/ddns.json page/package.json page/package-lock.json page/plugin.config.js page/vite.config.js page/index.html page/src --transform='s,^images/ddns\.png$,page/public/icon.png,' images/ddns.png
on "docker run --rm -i $limits $NODE_IMAGE sh -euc 'mkdir /w; cd /w; tar x; cd page; npm ci --no-audit --no-fund >&2; npm run build >&2; tar c dist'" <"$tmp/page-src.tar" >"$tmp/page.tar"

for arch in amd64 arm64; do
	deb=ddns-$version-1+mos-plugin_$arch.deb
	if [ "$arch" = amd64 ]; then sum=$BIN_SHA256_amd64; else sum=$BIN_SHA256_arm64; fi
	# every Go file but the checks: a list by hand once left one out
	tar -cf "$tmp/src.tar" --exclude='*_test.go' LICENSE LICENSE.ddns-updater go.mod providers.json *.go cron -C "$tmp" page.tar
	on "docker run --rm -i $limits -e V=$version -e E=$epoch -e D=$deb -e A=$arch -e TAG=$DDNS_UPDATER -e SUM=$sum -e UP=$UPSTREAM -e \"T=$title\" $GO_IMAGE sh -euc 'mkdir /w; cd /w; tar x
			mkdir -p root/DEBIAN root/usr/bin/plugins root/usr/lib/mos-ddns root/usr/share/doc/mos-ddns root/var/www/mos-plugins root/etc/cron.d
			CGO_ENABLED=0 GOARCH=\$A go build -p 2 -trimpath -buildvcs=false -ldflags=\"-s -w -buildid= -X \\\"main.title=\$T\\\"\" -o root/usr/bin/plugins/mos-ddns . >&2
			curl -sSfL -o root/usr/lib/mos-ddns/ddns-updater \$UP/releases/download/\$TAG/ddns-updater_\${TAG#v}_linux_\$A
			echo \"\$SUM  root/usr/lib/mos-ddns/ddns-updater\" | sha256sum -c - >&2
			tar -xf page.tar; cp -R dist/ddns root/var/www/mos-plugins/
			cp cron root/etc/cron.d/mos-ddns
			cp LICENSE root/usr/share/doc/mos-ddns/copyright
			cp LICENSE.ddns-updater root/usr/share/doc/mos-ddns/LICENSE.ddns-updater
			printf \"%s\\n\" \"Package: mos-ddns\" \"Version: \$V-1+mos-plugin\" \"Architecture: \$A\" \"Maintainer: luuvasara <dev@localhost>\" \"Description: \$T for a MOS server, a front end to ddns-updater \$TAG\" >root/DEBIAN/control
			find root -type d -exec chmod 755 {} +
			find root -type f -exec chmod 644 {} +
			chmod 755 root/usr/bin/plugins/mos-ddns root/usr/lib/mos-ddns/ddns-updater
			find root -exec touch -h -d @\$E {} +
			SOURCE_DATE_EPOCH=\$E DPKG_DEB_THREADS_MAX=1 dpkg-deb --root-owner-group -Zxz --build root \$D >&2
			cat \$D'" <"$tmp/src.tar" >"$tmp/$deb"
	mv "$tmp/$deb" "dist/$deb"
	(cd dist && md5sum "$deb" | awk '{print $1}' >"$deb.md5" && sha256sum "$deb")
done
