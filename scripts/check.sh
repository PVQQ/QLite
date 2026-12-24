#!/bin/sh
set -eu
go test -count=1 ./...
go vet ./...
for s in scripts/*.sh root/etc/init.d/q-lite root/usr/libexec/rpcd/q-lite root/usr/lib/q-lite/*; do sh -n "$s"; done
sh -n install.sh
python3 -B scripts/sync_geo.py --check
python3 -B tests/sync_geo.py
python3 -B tests/pin.py
python3 -B tests/offline.py
python3 -B tests/probe.py
python3 -B tests/preflight.py
python3 -B tests/profiles.py
python3 -B tests/setup.py
python3 -B tests/upgrade.py
python3 -B tests/firewall.py
python3 -B tests/e750.py
python3 -B tests/service.py
python3 -B tests/core.py
