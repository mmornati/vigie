# Known-network list

`data/networks.json` feeds signal S11. It ships **empty**: Vigie does not publish accusations.
Operators can maintain their own list and point `VIGIE_NETWORKS_FILE` at it.

```json
{
  "version": 1,
  "networks": [
    {
      "id": "example-network",
      "source": "https://example.org/report-describing-the-network",
      "companies": ["Example Trading B.V."],
      "registration_numbers": ["12345678"],
      "registrant_hashes": ["<sha-256 as printed by `vigie check --debug`>"],
      "email_domains": ["example-contact-domain.com"],
      "myshopify": ["abc123-4d.myshopify.com"]
    }
  ]
}
```

Rules for a list kept in a public repository:

- companies and domains only — no names of natural persons;
- no raw e-mail addresses or phone numbers, only the salted hashes Vigie computes;
- every entry cites a public source.
