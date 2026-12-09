# Deployment

Vigie is one container with one volume. Put it behind a reverse proxy that terminates TLS; never expose
port 8080 directly.

## Checklist

1. **TLS in front.** Tokens travel in a header: plain HTTP would expose them. Let the proxy redirect HTTP to
   HTTPS and send `Strict-Transport-Security`.
2. **`VIGIE_DENY_IPS`** = the server's own public IPv4 and IPv6 addresses. Private and loopback ranges are
   always refused, but only you know your public addresses; with them listed, a check can never be pointed
   back at the host's other services.
3. **`VIGIE_TRUSTED_PROXIES`** = the network the proxy connects from (for Docker, the proxy network's subnet).
   Without it every request appears to come from the proxy, and one person's failed logins would lock out
   everyone.
4. **Dedicated network.** Do not attach the container to networks shared with other applications.
5. **Keep the hardening** from `docker-compose.yml`: read-only root filesystem, no capabilities,
   `no-new-privileges`, non-root user, memory and process limits. `/data` is the only writable path.
6. **Create one token per person** (see [API.md](API.md)) and hand each over through a channel you trust.
7. **Back up the volume** if you care about not re-issuing tokens. It holds token hashes and cached results;
   nothing about who checked what.

## Compose

```bash
VIGIE_DENY_IPS="203.0.113.10,2001:db8::10" VIGIE_TRUSTED_PROXIES="172.18.0.0/16" docker compose up -d --build
```

## Coolify / Traefik

Deploy the repository as a *Docker Compose* application. Set the variables above in the application's
environment, assign the domain to the `vigie` service on port 8080, and remove the `ports:` mapping (Traefik
reaches the container over its own network; set `VIGIE_TRUSTED_PROXIES` to that network's subnet).

## Optional: SMTP probe

`VIGIE_SMTP_PROBE=on` lets Vigie ask a shop's mail server whether the contact mailbox exists. It needs:

- outbound TCP port 25 (many providers and most home connections block it);
- `VIGIE_SMTP_HELO` = the server's host name, matching its reverse DNS;
- `VIGIE_SMTP_MAIL_FROM` = an address on a domain you control.

No message is ever sent. The dialogue is opened only towards the shop's own domain or large public mailbox
providers. Without the probe, Vigie still checks that the address's domain can receive mail.

## Updating

Rebuild and restart. The database schema is created on start; tokens and cache survive in the volume.
