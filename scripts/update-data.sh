#!/usr/bin/env bash
# Refreshes the reference files embedded in the binary.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

curl -fsS --max-time 30 -o data/rdap-dns.json https://data.iana.org/rdap/dns.json
echo "data/rdap-dns.json updated"

curl -fsSL --max-time 180 -o "$tmp/tranco.zip" https://tranco-list.eu/top-1m.csv.zip
unzip -q "$tmp/tranco.zip" -d "$tmp"
head -100000 "$tmp/top-1m.csv" | cut -d, -f2 | tr -d '\r' | LC_ALL=C sort -u > data/tranco-top100k.txt
echo "data/tranco-top100k.txt updated ($(wc -l < data/tranco-top100k.txt) domains)"
