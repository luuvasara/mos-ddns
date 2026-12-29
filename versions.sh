# shellcheck shell=bash
# What the package is built from. A newer ddns-updater is these lines and nothing else:
# the tag, the two checksums from its checksums.txt, and that of its source archive.
# Then read providers.json against the new release: test.sh says which fields differ.
export UPSTREAM=https://github.com/qdm12/ddns-updater
export DDNS_UPDATER=v2.10.0
export BIN_SHA256_amd64=868b9ab40374ea51d5caff09974414d2f9b5d5456e948f98391fdc3a15d51522
export BIN_SHA256_arm64=d7b27ec100c5b04be0c24d9b6586a223991f2511a10561b3b0119557ecf53c84
export SRC_SHA256=809407604d35bea7615bf02292f025ad46305b384a7c55c705410b4a1c0908a6
export NODE_IMAGE=node:22-bookworm-slim@sha256:c88745c2d38bc82ba20d2bdfdb18423b1d2b8968dbcfc6dbae140044ed14b31e
export GO_IMAGE=golang:1.27-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e
