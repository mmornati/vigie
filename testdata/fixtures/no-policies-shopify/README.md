# Fixture `no-policies-shopify`

**Synthetic.** Every name, number, address, phone number and e-mail here is invented, and
`maison-lumiere-fixture.com` is only a label: nothing is ever fetched from it.

A Shopify shop of designer goods on a domain a few weeks old. It is checked from a product page, which the
shop refuses to automated clients (429) while its home page answers. It publishes no legal notice, no terms
and no returns policy: the standard policy addresses answer "not found". Its contact page is an empty form.

Expected: the check starts again from the home page; S13 `no_legal_notice` and S8 `returns_policy_absent`
are found because the site itself says those pages do not exist. Its catalogue names three widely
counterfeited brands with no seller identified: S15 `brand_goods_unverified_seller`. Red.
