// Package custom talks to an OpenAI-compatible server the admin added, such as
// Ollama, llama.cpp or an online provider (POST {base}/chat/completions, GET
// {base}/models). detect.go asks the kinds it knows for model details.
package custom

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"cugachat/internal/provider"
)

type Server struct {
	Kind    string // see Kinds
	Name    string
	BaseURL string // e.g. http://192.168.1.50:11434/v1
}

// ErrNoList means the server answered but has no model list at {base}/models.
var ErrNoList = errors.New("the server has no model list")

// UnreachableError means there was no answer. Its text is shown in chats, so
// it leaves out the address; Unwrap has the cause.
type UnreachableError struct {
	Name string
	Err  error
}

func (e *UnreachableError) Error() string {
	return e.Name + " can't be reached right now. It may be turned off or still starting."
}

func (e *UnreachableError) Unwrap() error { return e.Err }

var client = &http.Client{
	Transport: &http.Transport{
		Proxy:       http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		// A local server may load the model and read the whole chat on a slow
		// computer before it answers. The caller's context is the real limit.
		ResponseHeaderTimeout: 15 * time.Minute,
		TLSHandshakeTimeout:   15 * time.Second,
		IdleConnTimeout:       90 * time.Second,
	},
	// Chats and the key only go to the address the admin entered.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (s *Server) ChatStream(ctx context.Context, apiKey string, req provider.ChatRequest, onDelta func(provider.Delta)) (*provider.Result, error) {
	c := &provider.OpenAICompat{BaseURL: s.BaseURL, Client: client}
	res, err := c.ChatStream(ctx, apiKey, req, onDelta)
	// OpenAI's newer models refuse max_tokens and name its replacement.
	var apiErr *provider.APIError
	if req.MaxTokens > 0 && errors.As(err, &apiErr) && apiErr.Status == http.StatusBadRequest &&
		strings.Contains(apiErr.Message, "max_completion_tokens") {
		c.MaxCompletionTokens = true
		res, err = c.ChatStream(ctx, apiKey, req, onDelta)
	}
	// OpenRouter reports what each reply really cost, in dollars.
	if s.Kind == OpenRouter && res != nil && res.Usage != nil {
		res.Usage.EstimatedCost = res.Usage.Cost
	}
	return res, s.explain(ctx, err)
}

// list returns what's at {base}/models, sorted by ID.
func (s *Server) list(ctx context.Context, apiKey string) ([]listed, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(s.BaseURL, "/")+"/models", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, &UnreachableError{s.Name, cause(err)}
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented:
		return nil, ErrNoList
	case resp.StatusCode != http.StatusOK:
		return nil, s.explain(ctx, provider.ReadAPIError(resp))
	}
	var out struct {
		Data []listed `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&out); err != nil {
		return nil, errors.New("the server's answer isn't a model list; check the base URL, which usually ends in /v1")
	}
	slices.SortFunc(out.Data, func(a, b listed) int { return strings.Compare(a.ID, b.ID) })
	out.Data = slices.CompactFunc(out.Data, func(a, b listed) bool { return a.ID == b.ID })
	return slices.DeleteFunc(out.Data, func(m listed) bool { return m.ID == "" }), nil
}

// explain turns transport errors and redirects into something readable.
func (s *Server) explain(ctx context.Context, err error) error {
	var apiErr *provider.APIError
	if errors.As(err, &apiErr) && apiErr.Status >= 300 && apiErr.Status < 400 {
		return fmt.Errorf("%s redirects to another address (HTTP %d); an admin needs to enter that address as its base URL", s.Name, apiErr.Status)
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) && ctx.Err() == nil {
		return &UnreachableError{s.Name, cause(err)}
	}
	return err
}

// cause drops the request line from a transport error, keeping the reason.
func cause(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err
	}
	return err
}
