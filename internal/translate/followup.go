package translate

// TranslateFollowup converts a follow-up request in `from` format into a
// To-format follow-up request using the registered pair's Followup
// converter -- the production consumption seam for Pair.Followup, which
// the registry wires (openai -> cursor via ConvertCursorFollowupRequest)
// but nothing called before this.
//
// It mirrors translateRequest's preprocessing: openai sources are
// stripped per the target format's strip config before conversion, and
// the converter's output is stripped per the target format. A follow-up
// request carries only the continuation turn; a converter that refuses
// carried history (Cursor) propagates that refusal as an
// *UnrepresentableError. It returns *UnrepresentableError when no pair
// or no Followup converter is registered for the direction, so a missing
// follow-up path is a loud refusal, never a silent pass-through.
func TranslateFollowup(from, to Format, req any) (any, error) {
	if from == to {
		return req, nil
	}
	p, ok := PairForOf(from, to)
	if !ok || p == nil {
		return nil, unrep("no follow-up translation pair %s -> %s", from, to)
	}
	if p.Followup == nil {
		return nil, unrep("no follow-up converter registered for %s -> %s", from, to)
	}
	// Strip the canonical request per the target format's strip config
	// before conversion, same as translateRequest's request path.
	if from == FormatOpenAI {
		canonical, err := chatRequestValue(req)
		if err != nil {
			return nil, err
		}
		dep, err := applyRequestDepth(to, canonical)
		if err != nil {
			return nil, err
		}
		stripped, err := StripCanonical(to, dep)
		if err != nil {
			return nil, err
		}
		req = stripped
	}
	out, err := p.Followup(req)
	if err != nil {
		return nil, mapRequestError(p, err)
	}
	stripped, err := StripTarget(to, out)
	if err != nil {
		return nil, mapRequestError(p, err)
	}
	return stripped, nil
}
