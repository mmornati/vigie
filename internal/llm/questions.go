package llm

// Question IDs. Every provider answers the same questions.
const (
	QReturnAddressOnRequest = "return_address_on_request"
	QReturnsToAsia          = "returns_to_asia"
	QShipsFromAsia          = "ships_from_asia"
	QClosingStory           = "closing_story"
	QEntityCountry          = "entity_country"
)

// NotStated is the "no answer in the text" choice.
const NotStated = "not_stated"

func yesOnly(v string) bool { return v == Yes }

// Countries are the seats a model may name for the legal entity.
var Countries = []Choice{
	{"FR", "France"}, {"NL", "the Netherlands"}, {"BE", "Belgium"}, {"DE", "Germany"},
	{"ES", "Spain"}, {"IT", "Italy"}, {"LU", "Luxembourg"}, {"IE", "Ireland"},
	{"GB", "the United Kingdom"}, {"US", "the United States"}, {"CN", "mainland China"},
	{"HK", "Hong Kong"}, {"SG", "Singapore"}, {"AE", "the United Arab Emirates"},
	{"CY", "Cyprus"}, {"OTHER", "another country"},
	{NotStated, "the text does not say where the company is registered"},
}

// Questions are the Decide questions, in a fixed order.
var Questions = []Question{
	{
		ID:          QReturnAddressOnRequest,
		Instruction: "Does the shop withhold its return address, saying it is only given on request, by e-mail or after contacting customer service?",
		Positive:    yesOnly,
	},
	{
		ID:          QReturnsToAsia,
		Instruction: "Do the pages say that returned items must be sent to an address in Asia (for example China or Hong Kong)?",
		Positive:    yesOnly,
	},
	{
		ID:          QShipsFromAsia,
		Instruction: "Do the pages say that orders are shipped from Asia (for example from China, Hong Kong or an Asian warehouse)?",
		Positive:    yesOnly,
	},
	{
		ID:          QClosingStory,
		Instruction: "Does the shop say it is closing down or liquidating its stock (a closing sale, \"everything must go\", end of activity)?",
		Positive:    yesOnly,
	},
	{
		ID:          QEntityCountry,
		Instruction: "In which country is the company that operates the shop registered, according to its legal notice or terms? Answer only from an explicit statement of the company's seat or registration; shipping destinations and languages are not evidence.",
		Choices:     Countries,
		Positive:    func(v string) bool { return v != NotStated && v != "OTHER" },
	},
}

// allowed lists the valid answers of a question for a generative model.
func (q Question) allowed() []string {
	if len(q.Choices) == 0 {
		return []string{Yes, No}
	}
	out := make([]string, 0, len(q.Choices))
	for _, c := range q.Choices {
		out = append(out, c.Key)
	}
	return out
}

func (q Question) allows(value string) bool {
	for _, v := range q.allowed() {
		if v == value {
			return true
		}
	}
	return false
}
