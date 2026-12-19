# Embedded reference data

| File | Source | Refresh |
|---|---|---|
| `rdap-dns.json` | IANA RDAP bootstrap, <https://data.iana.org/rdap/dns.json> | `scripts/update-data.sh` |
| `tranco-top100k.txt` | First 100 000 domains of the [Tranco list](https://tranco-list.eu) (Le Pochat et al., NDSS 2019) | `scripts/update-data.sh` |
| `networks.json` | Known-network list, empty by design — see `docs/NETWORKS.md` | by hand |
| `whois.txt` | WHOIS servers of the TLDs that have no RDAP service and whose registry gives the creation date | by hand |
| `brands.txt` | Widely counterfeited brands, written by hand; ambiguous names left out | by hand |
