package mcp

import (
	"crypto/rand"
	"errors"
)

// consent names a question that the user said yes to. Only one that was asked can match it.
type consent struct {
	Proposal string `json:"proposal_id"`
	Question string `json:"question"`
}

// changeOutput answers the tools that change a setting once the user agreed.
type changeOutput struct {
	State   downloadState `json:"state"`
	Confirm *consent      `json:"confirm,omitempty"`
	Next    string        `json:"next,omitempty"`
	Result  string        `json:"result,omitempty"`
}

var errNotAgreed = errors.New("the user has not agreed yet")

// agree returns no error once the user said yes to text, which has to tell all that will happen.
// Until then, the caller answers with what it returns.
func (s *server) agree(text string, confirm *consent) (changeOutput, error) {
	if confirm != nil {
		return changeOutput{}, s.settle(*confirm, text)
	}
	id := rand.Text()
	s.questions.Store(id, text)
	return changeOutput{
		State: needsConfirmation, Confirm: &consent{Proposal: id, Question: text},
		Next: "Nothing was changed. Ask the user this question, with yes and no. " + askYourself +
			" Only if they agree, call again with this confirm object, unchanged, and the same " +
			"arguments.",
	}, errNotAgreed
}

// settle uses up the question, so that one yes changes one thing once.
func (s *server) settle(confirm consent, text string) error {
	asked, ok := s.questions.LoadAndDelete(confirm.Proposal)
	if !ok || asked != text || confirm.Question != text {
		return problem("the answer belongs to no question that was asked, so nothing was " +
			"changed; call again without confirm")
	}
	return nil
}

// unsettled tells what still needs an answer from what went wrong.
func unsettled(err error) error {
	if errors.Is(err, errNotAgreed) {
		return nil
	}
	return err
}
