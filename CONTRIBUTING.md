# Contributing to Vigie

Thank you for helping. Vigie is a small project with a narrow goal: tell a family member, in plain words,
whether an online shop deserves a second look before they pay. Contributions that keep it explainable,
private and easy to self-host are welcome.

## Ways to help

- **Report a wrong verdict.** A shop flagged for a bad reason, or one that slipped through. Open an issue
  and say which signal misfired and what the page actually says. Describe the pattern rather than accusing
  a shop: an issue is public, and a verdict is an indication, not a proof.
- **Add a language or a country.** Page names, legal forms, company registers.
- **Improve a signal**, the extension, the phone recipes or the documentation.
- **Report a vulnerability** privately, through the [security policy](SECURITY.md). Never in an issue.

For anything larger than a fix, open an issue first so we can agree on the approach.
[docs/PLAN.md](docs/PLAN.md) explains every signal, its weight and the threat model.

## Set up

You need Go (the version in `go.mod`) and Node.js for the extension tests. Docker is only needed for the
image and the smoke test.

```bash
go build -o vigie ./cmd/vigie
```

```bash
./vigie check -lang en https://shop.example/
```

## Working on a verdict

A wrong verdict becomes a test before it becomes a fix.

```bash
./vigie record -out /tmp/shop https://shop.example/
```

saves everything the check received and a `fixture.json` expecting what it got. That directory holds
a real shop's pages: keep it out of the repository. Rewrite it by hand as an invented shop under
`testdata/fixtures/<name>/` that shows the same pattern, state what it must get (the verdict, and the
signals that matter with their reason), then:

```bash
./vigie eval
```

replays every fixture offline and prints what differs. A fixture for a weakness you are not fixing in
the same pull request carries `"known_gap": "<why>"`: the run stays green, and turns red the day the
gap closes so that the marker gets removed. [docs/PLAN.md](docs/PLAN.md) section 3.8 has the details.

## Before you open a pull request

Run what the CI runs:

```bash
test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...
```

```bash
node --test extension/tests/lib.test.mjs web/tests/page.test.mjs
```

`web/app/lib.js` is a copy of `extension/lib.js`: after changing one, copy it over the other.

If you changed the documentation or the site:

```bash
pip install -r requirements-docs.txt && zensical build --strict
```

The CI also runs staticcheck, govulncheck, a secret scan, Semgrep, and builds and smoke-tests the image.

## Rules of the house

**The verdict stays deterministic.** Signals and scoring are plain code with tests. The optional model
layer may add a reason for suspicion; it must never be able to remove one or to raise a score.

**Unknown is not a pass.** When a check cannot be run, the signal is `unknown` and coverage goes down. Do
not turn a missing answer into a clear, or into a hit.

**Nothing from the analysed site reaches the user as text.** Messages are fixed sentences with parameters,
in French and English (`internal/i18n`). A new message needs both languages.

**Every network call goes through the guarded fetcher** (`internal/netguard`). No direct HTTP client, no
new outbound destination without discussing it first.

**No unauthenticated check.** Every route that triggers an analysis requires a token.

**Fixtures are invented.** Tests, screenshots, the video and the site use made-up shops
(`boutique-fixture.fr`…) and made-up companies. Do not commit a real shop's pages, a real person's name, or
real registrant data.

**No secrets, no personal data.** No keys, tokens, server addresses or e-mail addresses in code, tests,
documentation or commit messages. Keys live in the environment.

**A change in behaviour comes with a test** and, when it changes what a signal means, an update to
[docs/PLAN.md](docs/PLAN.md).

## Pull requests

- One topic per pull request, with a description of what changed and how you checked it. Say plainly what
  you did not test.
- Code, comments, commits and documentation are in English.
- Keep the diff focused: no drive-by reformatting, no new dependency without a reason.
- The CI must be green before a merge.

### The iPhone shortcut

`shortcuts/build.py` generates the shortcut; the signed files under `site/shortcuts/` are committed because
signing only works on a Mac:

```bash
python3 shortcuts/build.py fr build/Vigie-fr.shortcut
```

```bash
shortcuts sign --mode anyone --input build/Vigie-fr.shortcut --output site/shortcuts/fr/Vigie.shortcut
```

Do the same for `en`. `preview()` in that file builds the answer page for a sample answer, to check it in
a browser without a phone.

## Releasing

For maintainers. A release is a tag on `main`:

1. Set the same version in `extension/manifest.json` (the release script refuses a mismatch).
2. `scripts/release.sh vX.Y.Z /tmp/dist` builds the files locally, to see them before anything is public.
3. Tag `vX.Y.Z` and push the tag. The *Release* workflow tests, builds, publishes the image to
   `ghcr.io/mmornati/vigie` and creates the GitHub release with generated notes: rewrite them for people
   who run a server.

## Licence

Vigie is released under the [MIT licence](LICENSE). By contributing, you agree that your contribution is
released under the same licence.
