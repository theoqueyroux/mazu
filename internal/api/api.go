// Package api makes JSON requests to the services' HTTP APIs.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// maxErrorBody has room for a list of everything that a service refuses.
const maxErrorBody = 64 << 10

// Client sends requests to one service.
type Client struct {
	BaseURL string
	Header  http.Header
	HTTP    http.Client
}

// StatusError is a response outside the 2xx range. Body can repeat a secret from the request, so it
// is only there to be recognised: never print it, log it or pass it to an assistant.
type StatusError struct {
	Method, Path string
	Code         int
	Body         string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("%s %s: %d %s", e.Method, e.Path, e.Code, http.StatusText(e.Code))
}

// Get decodes the response to a GET request into result.
func (c *Client) Get(ctx context.Context, path string, result any) error {
	return c.Do(ctx, http.MethodGet, path, nil, result)
}

// Do sends body as JSON and decodes the response into result. Either may be nil.
func (c *Client) Do(ctx context.Context, method, path string, body, result any) error {
	var reader io.Reader
	if body != nil {
		content, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("%s %s: encode: %w", method, path, err)
		}
		reader = bytes.NewReader(content)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
	if err != nil {
		return err
	}
	if c.Header != nil {
		request.Header = c.Header.Clone()
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.HTTP.Do(request)
	if err != nil {
		return err
	}
	return Decode(method, path, response, result)
}

// Decode checks the status of response and reads its JSON into result, which may be nil.
func Decode(method, path string, response *http.Response, result any) error {
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return statusError(method, path, response)
	}
	if result == nil {
		return nil
	}
	if err := json.NewDecoder(response.Body).Decode(result); err != nil {
		return fmt.Errorf("%s %s: decode: %w", method, path, err)
	}
	return nil
}

func statusError(method, path string, response *http.Response) error {
	text, err := io.ReadAll(io.LimitReader(response.Body, maxErrorBody))
	if err != nil {
		return fmt.Errorf("%s %s: %s: %w", method, path, response.Status, err)
	}
	body := strings.TrimSpace(string(text))
	return &StatusError{Method: method, Path: path, Code: response.StatusCode, Body: body}
}
