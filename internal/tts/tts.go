// Package tts talks to an OpenAI-compatible text-to-speech server
// (POST {base}/audio/speech). Browsers never call it directly: text goes
// through CugaChat, which holds the key.
package tts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"sort"
	"strings"
	"time"

	"cugachat/internal/provider"
)

// MaxInputChars is OpenAI's limit on the text of one request. The web app
// sends a reply in much shorter pieces.
const MaxInputChars = 4096

// maxAudioBytes bounds a reply: 4096 characters of MP3 is about 5 MB.
const maxAudioBytes = 25 << 20

// Sample is what the admin's Test button says.
const Sample = "Hello from CugaChat. This is how replies will sound."

type Client struct {
	BaseURL string // e.g. http://kokoro:8880/v1
	APIKey  string // optional; local servers often need none
	Client  *http.Client
}

// Generous: a CPU-only local server can be slow.
var defaultClient = &http.Client{Timeout: 2 * time.Minute}

func (c *Client) do(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	hc := c.Client
	if hc == nil {
		hc = defaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		return nil, provider.ReadAPIError(resp)
	}
	return resp, nil
}

// Speak returns text spoken as audio, and the audio's content type. MP3 is
// requested because every browser plays it, including iOS Safari.
func (c *Client) Speak(ctx context.Context, text, model, voice string, speed float64) ([]byte, string, error) {
	in := map[string]any{"model": model, "input": text, "voice": voice, "response_format": "mp3"}
	// Some models reject the field, so only send it when it matters.
	if speed != 0 && speed != 1 {
		in["speed"] = speed
	}
	b, err := json.Marshal(in)
	if err != nil {
		return nil, "", err
	}
	resp, err := c.do(ctx, http.MethodPost, "/audio/speech", bytes.NewReader(b))
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	ctype, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	switch {
	case strings.HasPrefix(ctype, "audio/"):
	case ctype == "", ctype == "application/octet-stream", ctype == "binary/octet-stream":
		ctype = "audio/mpeg"
	default:
		return nil, "", fmt.Errorf("unexpected reply from speech server (expected audio, got %s)", ctype)
	}
	audio, err := io.ReadAll(io.LimitReader(resp.Body, maxAudioBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(audio) == 0 {
		return nil, "", errors.New("the speech server sent no audio")
	}
	if len(audio) > maxAudioBytes {
		return nil, "", errors.New("the speech server sent too much audio")
	}
	return audio, ctype, nil
}

// ListVoices returns the voices at GET {base}/audio/voices. That isn't part
// of OpenAI's API, but Kokoro-FastAPI and others have it. Voices may be plain
// names or objects.
func (c *Client) ListVoices(ctx context.Context) ([]string, error) {
	resp, err := c.do(ctx, http.MethodGet, "/audio/voices", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out struct {
		Voices []json.RawMessage `json:"voices"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("unexpected reply from speech server: %w", err)
	}
	voices := make([]string, 0, len(out.Voices))
	for _, raw := range out.Voices {
		var name string
		if json.Unmarshal(raw, &name) != nil {
			var v struct {
				ID      string `json:"id"`
				VoiceID string `json:"voice_id"`
				Name    string `json:"name"`
			}
			if json.Unmarshal(raw, &v) != nil {
				continue
			}
			for _, name = range []string{v.ID, v.VoiceID, v.Name} {
				if name != "" {
					break
				}
			}
		}
		if name != "" {
			voices = append(voices, name)
		}
	}
	sort.Strings(voices)
	return voices, nil
}
