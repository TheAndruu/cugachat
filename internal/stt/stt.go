// Package stt talks to an OpenAI-compatible speech-to-text server
// (POST {base}/audio/transcriptions, GET {base}/models). Browsers never call
// it directly: audio goes through CugaChat, which holds the key.
package stt

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"sort"
	"strings"
	"time"

	"cugachat/internal/provider"
)

// MaxAudioBytes matches OpenAI's upload limit for transcriptions.
const MaxAudioBytes = 25 << 20

// MinAudioBytes is the smallest upload worth sending. A tap stopped before
// any audio was captured still yields a few header bytes (iOS Safari sends
// 5), which providers answer with an opaque error; a one-word reply is
// several KB.
const MinAudioBytes = 1024

// Sample is a short spoken clip ("Hello from CugaChat") for the admin's Test button.
//
//go:embed sample.wav
var Sample []byte

type Client struct {
	BaseURL string // e.g. http://whisper:8000/v1
	APIKey  string // optional; local servers often need none
	Client  *http.Client
}

// Generous: a CPU-only local server can take a while on a long recording.
var defaultClient = &http.Client{Timeout: 5 * time.Minute}

func (c *Client) http() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	return defaultClient
}

func (c *Client) url(path string) string {
	return strings.TrimRight(c.BaseURL, "/") + path
}

func (c *Client) auth(req *http.Request) {
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
}

// Transcribe sends audio and returns the recognized text. language is an
// optional ISO-639-1 code; empty lets the server detect it.
func (c *Client) Transcribe(ctx context.Context, audio []byte, filename, contentType, model, language string) (string, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if filename == "" {
		filename = "audio.webm"
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename=%q`, filename))
	h.Set("Content-Type", contentType)
	fw, err := mw.CreatePart(h)
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(audio); err != nil {
		return "", err
	}
	fields := [][2]string{{"model", model}, {"response_format", "json"}}
	if language != "" {
		fields = append(fields, [2]string{"language", language})
	}
	for _, f := range fields {
		if err := mw.WriteField(f[0], f[1]); err != nil {
			return "", err
		}
	}
	if err := mw.Close(); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url("/audio/transcriptions"), &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Accept", "application/json")
	c.auth(req)
	resp, err := c.http().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return "", provider.ReadAPIError(resp)
	}
	var out struct {
		Text *string `json:"text"`
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if err := json.Unmarshal(b, &out); err != nil || out.Text == nil {
		return "", fmt.Errorf("unexpected reply from speech server (expected JSON with a \"text\" field)")
	}
	return strings.TrimSpace(*out.Text), nil
}

// ListModels returns the model ids the server reports at GET {base}/models.
func (c *Client) ListModels(ctx context.Context) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url("/models"), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	c.auth(req)
	resp, err := c.http().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, provider.ReadAPIError(resp)
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("unexpected reply from speech server: %w", err)
	}
	ids := make([]string, 0, len(out.Data))
	for _, m := range out.Data {
		if m.ID != "" {
			ids = append(ids, m.ID)
		}
	}
	sort.Strings(ids)
	return ids, nil
}
