package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/theoqueyroux/projpira/internal/api"
	"github.com/theoqueyroux/projpira/internal/stack"
)

const checkServer = "run `projpira status` on the server to see what is wrong"

// problem is an error that may be shown: this package wrote all of it. Other errors can hold
// text from strangers, secrets or paths.
type problem string

func (p problem) Error() string { return string(p) }

// failed tells which service could not do what, without repeating what the service said.
func failed(service, action string, err error) error {
	if known, ok := errors.AsType[problem](err); ok {
		return known
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return problem(fmt.Sprintf("%s did not %s in time; try again", service, action))
	}
	if status, ok := errors.AsType[*api.StatusError](err); ok {
		return problem(fmt.Sprintf("%s could not %s, it answered %d %s; its log at %s says why",
			service, action, status.Code, http.StatusText(status.Code), address(service)))
	}
	return problem(fmt.Sprintf("%s could not %s; %s", service, action, checkServer))
}

func address(service string) string {
	return fmt.Sprintf("http://127.0.0.1:%d on the server", stack.ByName(service).Port)
}
