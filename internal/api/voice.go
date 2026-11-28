// Endpoints vocaux : synthèse (TTS) pour lire les réponses, dicté
// (ASR) pour saisir au micro. Adaptateur DeepSeek derrière /api/voice.

package api

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/codemode/codemode/internal/voice"
)

const maxTTSRequest = 64 << 10 // 64 KiB body limit of the endpoint

type ttsBody struct {
	Text    string `json:"text"`
	VoiceID string `json:"voice_id"`
}

// handleVoiceTTS streams the synthesized audio of one text. The audio
// is proxied as it is synthesized so playback can start early.
func (s *Server) handleVoiceTTS(c *gin.Context) {
	if s.voice == nil || !s.voice.Available() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "voix non configurée : déclarez un fournisseur avec une clé"})
		return
	}
	var body ttsBody
	if err := c.ShouldBindJSON(&body); err != nil {
		badRequest(c, "invalid body: "+err.Error())
		return
	}
	body.Text = strings.TrimSpace(body.Text)
	if body.Text == "" {
		badRequest(c, "text is required")
		return
	}
	// Un caractère chinois facture 2 ; la marge couvre le pire cas.
	if len([]rune(body.Text))*2 > voice.MaxText || len(body.Text) > maxTTSRequest {
		badRequest(c, "text too long (10 000 caractères facturables maximum)")
		return
	}

	audio, contentType, err := s.voice.Synthesize(c.Request.Context(), body.Text, body.VoiceID)
	if err != nil {
		if errors.Is(err, contextDeadline()) {
			c.JSON(http.StatusGatewayTimeout, gin.H{"error": "synthèse interrompue"})
			return
		}
		s.log.Warn().Err(err).Msg("voice tts failed")
		c.JSON(http.StatusBadGateway, gin.H{"error": "synthèse échouée"})
		return
	}
	defer audio.Close()

	if contentType == "" {
		contentType = "audio/wav"
	}
	c.DataFromReader(http.StatusOK, -1, contentType, audio, nil)
}

// handleVoiceASR transcribes one audio recording (multipart field
// "file", WAV 16-bit PCM or Ogg Opus, ≤ 8 MiB, ≤ 120 s).
func (s *Server) handleVoiceASR(c *gin.Context) {
	if s.voice == nil || !s.voice.Available() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "voix non configurée : déclarez un fournisseur avec une clé"})
		return
	}
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		badRequest(c, "missing file field")
		return
	}
	defer file.Close()

	audio, err := io.ReadAll(io.LimitReader(file, (8<<20)+512))
	if err != nil {
		badRequest(c, "read upload failed")
		return
	}
	if len(audio) > 8<<20 {
		badRequest(c, "audio too large (8 MiB maximum)")
		return
	}
	name := header.Filename
	if name == "" {
		name = "speech.wav"
	}

	transcript, err := s.voice.Transcribe(c.Request.Context(), audio, name)
	if err != nil {
		s.log.Warn().Err(err).Msg("voice asr failed")
		c.JSON(http.StatusBadGateway, gin.H{"error": "transcription échouée"})
		return
	}
	c.JSON(http.StatusOK, transcript)
}

// contextDeadline is a tiny helper so errors.Is compares a deadline.
func contextDeadline() error { return errDeadline }

var errDeadline = errors.New("context deadline exceeded")
