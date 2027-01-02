#!/bin/bash
# Run every check in containers. Needs docker on an amd64 host and nothing else: the
# released ddns-updater it runs against is the amd64 one.
# BUILD_HOST=user@host runs them there; BUILD_WRAP goes before each command there, ex. a lock.
set -euo pipefail
cd "$(dirname "$0")"

# shellcheck source=versions.sh
. ./versions.sh
on() { if [ -n "${BUILD_HOST:-}" ]; then ssh -o BatchMode=yes "$BUILD_HOST" "${BUILD_WRAP:-} $*"; else bash -c "$*"; fi; }

{
	cat <<DOCKER
FROM $GO_IMAGE
RUN apt-get update -qq && apt-get install -y -qq jq shellcheck curl >/dev/null
RUN mkdir /upstream && curl -sSfL $UPSTREAM/archive/refs/tags/$DDNS_UPDATER.tar.gz -o /tmp/src.tgz && \
 echo "$SRC_SHA256  /tmp/src.tgz" | sha256sum -c - && tar -C /upstream --strip-components=1 -xzf /tmp/src.tgz
RUN curl -sSfL $UPSTREAM/releases/download/$DDNS_UPDATER/ddns-updater_${DDNS_UPDATER#v}_linux_amd64 -o /upstream/bin && \
 echo "$BIN_SHA256_amd64  /upstream/bin" | sha256sum -c - && chmod 755 /upstream/bin
DOCKER
} | on "docker build -q -t mos-ddns-test - >/dev/null"

# Unit checks, then the released ddns-updater itself against a stand-in service, without any network.
# Privileged, so that the checks can make control groups as root does on a server.
tar -c --exclude=./dist --exclude=./page/node_modules --exclude=./.git . |
	on "docker run --rm -i --privileged --network none --memory=1500m --memory-swap=1500m \
		--add-host members.dyndns.org:127.0.0.1 --add-host ipv4.cloudns.net:127.0.0.1 --add-host dyn.example.org:192.0.2.10 --add-host stand.test:127.0.0.1 --add-host home.stand.test:192.0.2.11 \
		mos-ddns-test bash -c 'mkdir /s && cd /s && tar xf - && \
		{ f=\$(gofmt -l .); [ -z \"\$f\" ] || { echo gofmt: \$f; gofmt -d .; false; }; } && go vet ./... && GOARCH=arm64 go vet ./... && go vet -tags e2e ./... && \
		shellcheck -S warning functions build.sh test.sh versions.sh && jq -e . providers.json maintainer.json plugins/*.json >/dev/null && \
		PROVIDER_SRC=/upstream go test -p 2 -count=1 -v ./... && \
		DDNS_BIN=/upstream/bin go test -tags e2e -run E2E -count=1 -v ./...'"

tar -c --exclude=node_modules page providers.json |
	on "docker run --rm -i --memory=1500m --memory-swap=1500m $NODE_IMAGE bash -c 'mkdir /s && cd /s && tar xf - && cd page && node --test test/*.test.js'"
