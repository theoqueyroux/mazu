package mcp

import (
	"crypto/rand"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const question = "question"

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
func (s *server) agree(
	request *mcp.CallToolRequest, text string, confirm *consent,
) (*mcp.CallToolResult, changeOutput, error) {
	if !canAsk(request) {
		if confirm != nil {
			return nil, changeOutput{}, s.settle(confirm.Proposal, text, confirm.Question == text)
		}
		id := s.askLater(text)
		return nil, changeOutput{
			State: needsConfirmation, Confirm: &consent{Proposal: id, Question: text},
			Next: "Nothing was changed. Ask the user this question. Only if they agree, call again " +
				"with the same arguments and this confirm object, unchanged.",
		}, errNotAgreed
	}
	answer, ok := request.Params.InputResponses[question].(*mcp.ElicitResult)
	if !ok {
		none := map[string]any{"type": "object", "properties": map[string]any{}}
		return ask(s.askLater(text), text, none), changeOutput{}, errNotAgreed
	}
	if answer.Action != "accept" {
		s.questions.Delete(request.Params.RequestState)
		return nil, changeOutput{
			State: declined,
			Next:  "The user did not agree or did not answer. Nothing was changed.",
		}, errNotAgreed
	}
	return nil, changeOutput{}, s.settle(request.Params.RequestState, text, true)
}

func (s *server) askLater(text string) string {
	id := rand.Text()
	s.questions.Store(id, text)
	return id
}

// settle uses up the question, so that one yes changes one thing once.
func (s *server) settle(id, text string, same bool) error {
	asked, ok := s.questions.LoadAndDelete(id)
	if !ok || asked != text || !same {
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

// ask shows a form with the fields of schema.
func ask(id, text string, schema map[string]any) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		InputRequests: mcp.InputRequestMap{question: &mcp.ElicitParams{
			Mode:            "form",
			Message:         text,
			RequestedSchema: schema,
		}},
		RequestState: id,
	}
}
