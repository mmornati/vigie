# Known networks

Signal S11 asks whether a shop belongs to an operator already known for bad shops. It has two
sources.

## What the server learns by itself

When a check ends at **high risk**, the server keeps digests (SHA-256) of what identifies the
shop's operator. The next shop that shares one of them gets a finding:

- 15 points for what a shop cannot simply borrow: the hashed domain holder, the Shopify store
  behind the domain, the advertising accounts its home page reports to;
- 5 points for a company or VAT number, because fraudulent shops print the number of real,
  unrelated companies. The message says so: "the same operator, or a borrowed number".

- Nothing readable is stored: neither the values nor the shop's name.
- A shop is remembered for 180 days after its last red verdict, and forgotten as soon as a new
  check no longer finds it red.
- Neither finding is a hard one: an operator may run a bad shop and a decent one.
- `VIGIE_LEARN_NETWORKS=off` turns it off.

It needs no configuration, and it only knows the shops your family has checked.

## Your own list

`data/networks.json` ships **empty**: Vigie does not publish accusations. You can keep your own
list and point `VIGIE_NETWORKS_FILE` at it. A match is a 25-point hard finding.

```json
{
  "version": 1,
  "networks": [
    {
      "id": "example-network",
      "source": "https://example.org/report-describing-the-network",
      "companies": ["Example Trading B.V."],
      "registration_numbers": ["12345678"],
      "registrant_hashes": ["<sha-256 printed by vigie fingerprint>"],
      "email_domains": ["example-contact-domain.com"],
      "myshopify": ["abc123-4d.myshopify.com"],
      "trackers": ["meta:123456789012345", "googleads:AW-1234567890"]
    }
  ]
}
```

To write an entry, ask Vigie what it sees of a shop of that network:

```bash
docker compose exec vigie vigie fingerprint https://shop.example/
```

It prints an entry with everything that could identify the operator. Give it an `id` and a
`source`, then **remove what is not specific to the operator**: a contact address at a public
mail provider, the number of a payment or hosting company, an agency's advertising account.
Anything you leave matches every shop that shows it.

Rules for a list kept in a public repository:

- companies and domains only, no names of natural persons;
- no raw e-mail addresses or phone numbers, only the salted hashes Vigie computes;
- every entry cites a public source.
