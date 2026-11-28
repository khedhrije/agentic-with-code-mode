// Package voice adapts the DeepSeek speech tools: text-to-speech
// (streamed WAV) and speech-to-text (whole-file transcription). It is
// an infrastructure adapter: the api layer calls it, the domain never
// knows it exists.
package voice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

// Client calls the TTS and ASR endpoints of one provider.
type Client struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

// New builds the client from a provider endpoint. baseURL is the
// provider root (e.g. https://api.deepseek.com).
func New(baseURL, apiKey string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		http:    &http.Client{Timeout: 120 * time.Second},
	}
}

// Available reports whether the client has credentials.
func (c *Client) Available() bool {
	return c.baseURL != "" && c.apiKey != ""
}

// Voices accepted by the endpoint.
const (
	VoiceStella = "stella"
	VoiceTide   = "tide"
)

// MaxText is the endpoint limit in billed characters.
const MaxText = 10_000

// Synthesize streams the spoken audio of text (Markdown filtered by
// the endpoint). The caller must close the returned body.
func (c *Client) Synthesize(ctx context.Context, text, voiceID string) (io.ReadCloser, string, error) {
	if voiceID != VoiceTide {
		voiceID = VoiceStella
	}
	body, err := json.Marshal(map[string]any{
		"text":             text,
		"voice_id":         voiceID,
		"format":           "wav",
		"filter_markdown":  true,
	})
	if err != nil {
		return nil, "", fmt.Errorf("voice tts: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.baseURL+"/v1/tools/tts", bytes.NewReader(body))
	if err != nil {
		return nil, "", fmt.Errorf("voice tts: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("voice tts: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, "", fmt.Errorf("voice tts: %s: %s", resp.Status, string(msg))
	}
	return resp.Body, resp.Header.Get("Content-Type"), nil
}

// Transcript is the ASR result.
type Transcript struct {
	Text       string `json:"text"`
	DurationMS int    `json:"duration_ms"`
}

// Transcribe sends one whole audio file (WAV or Ogg Opus) and returns
// the transcript.
func (c *Client) Transcribe(ctx context.Context, audio []byte, filename string) (*Transcript, error) {
	if len(audio) == 0 {
		return nil, errors.New("voice asr: empty audio")
	}
	if len(audio) > 8<<20 {
		return nil, errors.New("voice asr: file larger than 8 MiB")
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("file", filename)
	if err != nil {
		return nil, fmt.Errorf("voice asr: %w", err)
	}
	if _, err := part.Write(audio); err != nil {
		return nil, fmt.Errorf("voice asr: %w", err)
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("voice asr: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.baseURL+"/v1/tools/asr", &buf)
	if err != nil {
		return nil, fmt.Errorf("voice asr: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", w.FormDataContentType())

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("voice asr: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("voice asr: %s: %s", resp.Status, string(msg))
	}
	var out Transcript
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("voice asr: decode: %w", err)
	}
	return &out, nil
}
