# Security policy

Vigie fetches untrusted web content on behalf of its users, so security reports are welcome.

## Reporting a vulnerability

Please **do not open a public issue**. Use GitHub's private reporting instead:
<https://github.com/mmornati/vigie/security/advisories/new>

Include what you observed, how to reproduce it, and the version or commit.
You should get a first answer within a week.

## Scope

Of particular interest:

- any way to make the server connect to a private, loopback or otherwise non-public address (SSRF);
- any way to use the API without a valid token, or to learn a token;
- any way to make a remote executor reach the network it runs in, return what it read there, run something, or
  send its token elsewhere;
- any way for an executor, or its token, to do more than return reports on the sites it was given;
- any way for an analysed shop to obtain a better verdict by attacking the analysis itself
  (including prompt injection against the optional model layer);
- leaks of personal data or of users' checked domains.

What is in place, and the limits we know of, are in [`docs/SAFEGUARDS.md`](docs/SAFEGUARDS.md). The design and
threat model are in [`docs/PLAN.md`](docs/PLAN.md), section 5.
