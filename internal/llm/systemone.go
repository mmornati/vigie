package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// SystemOne talks to a decision model over the System One protocol, as
// served by Typesafe (Jev) and by gateways that expose the same path. The
// model returns typed answers with probabilities and no text, so it can
// only fill the Decide role.
type SystemOne struct {
	// BaseURL is the host prefix; "/v1/systemone" is appended.
	BaseURL string
	Model   string
	Key     string
	Client  *http.Client
}

type s1Question struct {
	Type         string            `json:"type"`
	Instructions string            `json:"instructions"`
	Criteria     map[string]string `json:"criteria,omitempty"`
}

type s1Request struct {
	Model     string                `json:"model"`
	State     string                `json:"state"`
	Questions map[string]s1Question `json:"questions"`
}

type s1Answer struct {
	Type          string             `json:"type"`
	Noul          *float64           `json:"noul"`
	Choice        string             `json:"choice"`
	Probabilities map[string]float64 `json:"probabilities"`
}

// Hosts add their own top-level fields (id, provider, usage); only the
// answers are read, and each one is validated below.
type s1Response struct {
	Answers map[string]json.RawMessage `json:"answers"`
}

// Decide sends every question in one request.
func (s *SystemOne) Decide(ctx context.Context, doc Document, questions []Question) (Answers, error) {
	req := s1Request{Model: s.Model, State: doc.render(), Questions: map[string]s1Question{}}
	for _, q := range questions {
		if len(q.Choices) == 0 {
			req.Questions[q.ID] = s1Question{Type: "noul", Instructions: q.Instruction}
			continue
		}
		criteria := make(map[string]string, len(q.Choices))
		for _, c := range q.Choices {
			criteria[c.Key] = c.Description
		}
		req.Questions[q.ID] = s1Question{Type: "choice", Instructions: q.Instruction, Criteria: criteria}
	}
	var resp s1Response
	if err := postJSON(ctx, s.Client, "systemone", joinURL(s.BaseURL, "/v1/systemone"), s.Key, req, &resp); err != nil {
		return nil, err
	}
	if resp.Answers == nil {
		return nil, fmt.Errorf("%w: no answers", ErrInvalid)
	}
	out := Answers{}
	for _, q := range questions {
		raw, ok := resp.Answers[q.ID]
		if !ok {
			continue
		}
		var a s1Answer
		if json.Unmarshal(raw, &a) != nil {
			continue
		}
		// A refusal, or any answer that is not exactly what was asked, is
		// dropped: the signal it feeds stays as the rules left it.
		switch {
		case len(q.Choices) == 0 && a.Type == "noul" && a.Noul != nil && validProb(*a.Noul):
			if *a.Noul >= 0.5 {
				out[q.ID] = Answer{Value: Yes, Prob: *a.Noul}
			} else {
				out[q.ID] = Answer{Value: No, Prob: 1 - *a.Noul}
			}
		case len(q.Choices) > 0 && a.Type == "choice" && q.allows(a.Choice):
			if p, ok := a.Probabilities[a.Choice]; ok && validProb(p) {
				out[q.ID] = Answer{Value: a.Choice, Prob: p}
			}
		}
	}
	return out, nil
}

// validProb also rejects NaN, which fails every comparison.
func validProb(p float64) bool { return p >= 0 && p <= 1 }
