#!/usr/bin/env bash
# Refreshes the reference files embedded in the binary.
set -euo pipefail
cd "$(dirname "$0")/.."
curl -fsS --max-time 30 -o data/rdap-dns.json https://data.iana.org/rdap/dns.json
echo "data/rdap-dns.json updated"
