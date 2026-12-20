package signals

// weights is the full weight of each signal, in catalogue order.
var weights = func() map[string]int {
	out := map[string]int{}
	for _, r := range All(Evidence{}) {
		out[r.ID] = r.Weight
	}
	return out
}()

// silent are the codes of a signal that does not apply to the shop: it
// carries no weight (see notApplicable).
var silent = map[string]bool{"not_french_presentation": true, "no_network_list": true, "no_article_list": true}

// Weight is what a result that travelled without its weight (through the
// cache, from a remote executor) weighs; 0 for a signal this version does
// not have.
func Weight(r Result) int {
	if r.State == Clear && silent[r.Code] {
		return 0
	}
	return weights[r.ID]
}

// FullWeight is the largest penalty signal id can apply.
func FullWeight(id string) int { return weights[id] }

// missing are the unknowns another reading of the same site may settle: a
// page or a list of products that was not obtained.
var missing = map[string]bool{
	"contact_pages_not_found": true, "site_pages_not_found": true, "no_returns_policy_found": true,
	"no_shipping_policy_found": true, "no_product_data": true, "no_product_dates": true, "no_product_titles": true,
}

// absence are the hits that rest on something not being seen. They are true
// of the pages that were read: a reading that saw the thing settles them.
var absence = map[string]bool{
	"no_phone": true, "no_contact_email": true, "returns_policy_absent": true,
	"no_legal_notice": true, "no_legal_entity": true, "legal_mentions_missing": true,
}

// addressSeen are the unknowns of S7 that say an address was found.
var addressSeen = map[string]bool{"email_not_checked": true, "email_check_inconclusive": true}

// tentative reports whether a hit may be withdrawn by a more complete
// reading: it rests on an absence, or on the domain's holder standing in for
// a legal notice that was not read.
func tentative(r Result) bool {
	return r.State == Hit && (absence[r.Code] || (r.ID == "S2" && r.Params["source"] == "registrant"))
}

// Incomplete reports whether results could gain from another reading of the
// site, knowing that some of its pages were refused.
func Incomplete(results []Result) bool {
	for _, r := range results {
		if (r.State == Unknown && missing[r.Code]) || tentative(r) {
			return true
		}
	}
	return false
}

// Combine puts two readings of the same site together, signal by signal. It
// is not an average: what one of them could not see says nothing against
// what the other saw. A finding replaces an unknown, and a warning is never
// softened by a reading that did not meet it, with one exception: a warning
// that something is missing gives way to a reading that found it.
func Combine(a, b []Result) []Result {
	out := append([]Result(nil), a...)
	if len(a) != len(b) {
		return out
	}
	for i := range out {
		if out[i].ID == b[i].ID && better(b[i], out[i]) {
			out[i] = b[i]
		}
	}
	settleBrands(out, a, b)
	return out
}

// better reports whether r should replace cur.
func better(r, cur Result) bool {
	switch {
	case tentative(cur) && tentative(r):
		// The one that saw more complains less.
		return r.Penalty < cur.Penalty
	case tentative(cur):
		return r.State != Unknown || (cur.Code == "no_contact_email" && addressSeen[r.Code])
	case tentative(r):
		return cur.State == Unknown && !(r.Code == "no_contact_email" && addressSeen[cur.Code])
	case r.State == Unknown:
		return false
	case cur.State == Unknown:
		return true
	case r.State == Hit:
		return cur.State != Hit || r.Penalty > cur.Penalty
	}
	// Two clears: one that applies to the shop says more.
	return cur.State == Clear && cur.Weight == 0 && r.Weight > 0
}

// settleBrands keeps S15 consistent with the signals it is drawn from: goods
// of a counterfeited brand are a finding only while the seller is not
// identified, which the other reading may have settled.
func settleBrands(out, a, b []Result) {
	var age, entity Result
	at := -1
	for i, r := range out {
		switch r.ID {
		case "S1":
			age = r
		case "S13":
			entity = r
		case "S15":
			at = i
		}
	}
	if at < 0 || out[at].Code != "brand_goods_unverified_seller" || sellerNotIdentified(age, entity) {
		return
	}
	for _, r := range []Result{a[at], b[at]} {
		if r.State == Clear && r.Weight > 0 {
			out[at] = r
			return
		}
	}
	out[at] = clear("S15", brandWeight, "brand_goods_identified_seller")
}
