package signals

import "testing"

func one(r Result) []Result { return []Result{r} }

func TestCombineKeepsWarningsAndFillsGaps(t *testing.T) {
	named := clear("S13", 25, "legal_entity_named")
	for name, c := range map[string]struct{ a, b, want Result }{
		"a finding replaces an unknown":    {unknown("S5", 20, "no_product_data"), hit("S5", 20, 20, "most_products_discounted", nil), hit("S5", 20, 20, "most_products_discounted", nil)},
		"a clear replaces an unknown":      {unknown("S13", 25, "site_pages_not_found"), named, named},
		"an unknown replaces nothing":      {clear("S9", 15, "shipping_ok"), unknown("S9", 15, "no_shipping_policy_found"), clear("S9", 15, "shipping_ok")},
		"a warning is not softened":        {hit("S9", 15, 15, "ships_from_asia", nil), clear("S9", 15, "shipping_ok"), hit("S9", 15, 15, "ships_from_asia", nil)},
		"the heavier warning stays":        {hit("S9", 15, 10, "ships_from_outside_eu", nil), hit("S9", 15, 15, "ships_from_asia", nil), hit("S9", 15, 15, "ships_from_asia", nil)},
		"a notice that was read":           {hit("S13", 25, 25, "no_legal_notice", nil), named, named},
		"a notice read, but incomplete":    {hit("S13", 25, 25, "no_legal_notice", nil), hit("S13", 25, 10, "legal_mentions_missing", nil), hit("S13", 25, 10, "legal_mentions_missing", nil)},
		"a placeholder is no absence":      {hit("S13", 25, 25, "legal_notice_placeholder", nil), named, hit("S13", 25, 25, "legal_notice_placeholder", nil)},
		"an address that bounces":          {hit("S7", 30, 10, "no_contact_email", nil), hit("S7", 30, 30, "mailbox_rejected", nil), hit("S7", 30, 30, "mailbox_rejected", nil)},
		"an address that was not checked":  {hit("S7", 30, 10, "no_contact_email", nil), unknown("S7", 30, "email_not_checked"), unknown("S7", 30, "email_not_checked")},
		"still no address":                 {hit("S7", 30, 10, "no_contact_email", nil), unknown("S7", 30, "contact_pages_not_found"), hit("S7", 30, 10, "no_contact_email", nil)},
		"the notice outranks the holder":   {hit("S2", 20, 15, "french_presentation_foreign_entity", map[string]any{"country": "NL", "source": "registrant"}), clear("S2", 20, "entity_in_france"), clear("S2", 20, "entity_in_france")},
		"a country from the notice stands": {hit("S2", 20, 15, "french_presentation_foreign_entity", map[string]any{"country": "NL", "source": "legal_notice"}), clear("S2", 20, "entity_in_france"), hit("S2", 20, 15, "french_presentation_foreign_entity", nil)},
	} {
		for order, got := range map[string]Result{"a+b": Combine(one(c.a), one(c.b))[0], "b+a": Combine(one(c.b), one(c.a))[0]} {
			if got.State != c.want.State || got.Penalty != c.want.Penalty || got.Code != c.want.Code {
				t.Errorf("%s (%s): %+v, want %+v", name, order, got, c.want)
			}
		}
	}
	// The same reading twice changes nothing: this is what an average would
	// have been good for, and it is not needed.
	all := All(Evidence{})
	for i, r := range Combine(all, all) {
		if r.ID != all[i].ID || r.Code != all[i].Code {
			t.Errorf("%s changed", r.ID)
		}
	}
}

// Goods of a counterfeited brand stop being a finding when the other reading
// identified the seller, and only then.
func TestCombineSettlesBrandGoodsWithTheSeller(t *testing.T) {
	brands := hit("S15", 20, 20, "brand_goods_unverified_seller", map[string]any{"brands": []string{"x"}})
	a := []Result{clear("S1", 30, "domain_age_ok"), hit("S13", 25, 25, "no_legal_notice", nil), brands}
	b := []Result{clear("S1", 30, "domain_age_ok"), clear("S13", 25, "legal_entity_named"), unknown("S15", 20, "no_product_titles")}
	if got := Combine(a, b)[2]; got.State != Clear || got.Code != "brand_goods_identified_seller" {
		t.Errorf("seller identified: %+v", got)
	}
	a[0] = hit("S1", 30, 30, "domain_age_lt_3m", nil)
	if got := Combine(a, b)[2]; got.State != Hit {
		t.Errorf("young domain: %+v", got)
	}
}

func TestWeightOfAResultThatTravelled(t *testing.T) {
	for _, ev := range []Evidence{{}, {Domain: "shop.example"}} {
		for _, r := range All(ev) {
			if got := Weight(Result{ID: r.ID, State: r.State, Code: r.Code}); got != r.Weight {
				t.Errorf("%s %s: %d, want %d", r.ID, r.Code, got, r.Weight)
			}
		}
	}
	if Weight(notApplicable("S15", "no_article_list")) != 0 || Weight(Result{ID: "S99"}) != 0 {
		t.Error("a signal that does not apply weighs nothing")
	}
}
