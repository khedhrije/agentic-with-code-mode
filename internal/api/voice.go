// Endpoints vocaux : synthèse (TTS) pour lire les réponses, dicté
// (ASR) pour saisir au micro. Adaptateur DeepSeek derrière /api/voice.

package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/codemode/codemode/internal/store"
	"github.com/codemode/codemode/internal/voice"
)

const maxTTSRequest = 64 << 10 // 64 KiB body limit of the endpoint

type ttsBody struct {
	Text           string `json:"text"`
	VoiceID        string `json:"voice_id"`
	ConversationID string `json:"conversation_id"`
}

// billedChars counts the billed characters of a synthesis: a Chinese
// character bills 2, any other character bills 1.
func billedChars(text string) float64 {
	total := 0.0
	for _, r := range text {
		if unicode.Is(unicode.Han, r) {
			total += 2
		} else {
			total++
		}
	}
	return total
}

// handleVoiceTTS streams the synthesized audio of one text. The audio
// is proxied as it is synthesized so playback can start early.
func (s *Server) handleVoiceTTS(c *gin.Context) {
	if s.voice == nil || !s.voice.Available() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "voix non configurée : déclarez un fournisseur avec une clé"})
		return
	}
	if settings, err := s.store.GetVoiceSettings(c.Request.Context()); err == nil && !settings.Enabled {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "le mode vocal est désactivé dans la configuration"})
		return
	}
	var body ttsBody
	if err := c.ShouldBindJSON(&body); err != nil {
		badRequest(c, "invalid body: "+err.Error())
		return
	}
	// La voix active vient des réglages ; celle du corps est ignorée.
	if settings, err := s.store.GetVoiceSettings(c.Request.Context()); err == nil && settings.VoiceID != "" {
		body.VoiceID = settings.VoiceID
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

	// Facturation : par 10 000 caractères facturables.
	chars := billedChars(body.Text)
	cost := chars / 10_000 * s.cfg.Pricing.TTSPer10kChars
	s.recordUsage(c, store.UsageTTS, body.ConversationID, "deepseek",
		chars, "chars", cost)
}

// handleVoiceASR transcribes one audio recording (multipart field
// "file", WAV 16-bit PCM or Ogg Opus, ≤ 8 MiB, ≤ 120 s).
func (s *Server) handleVoiceASR(c *gin.Context) {
	if s.voice == nil || !s.voice.Available() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "voix non configurée : déclarez un fournisseur avec une clé"})
		return
	}
	if settings, err := s.store.GetVoiceSettings(c.Request.Context()); err == nil && !settings.Enabled {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "le mode vocal est désactivé dans la configuration"})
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

	// Facturation : à l'heure d'audio, à la seconde près.
	seconds := float64(transcript.DurationMS) / 1000
	cost := seconds / 3600 * s.cfg.Pricing.ASRPerHour
	s.recordUsage(c, store.UsageASR, c.PostForm("conversation_id"), "deepseek",
		seconds, "seconds", cost)
}

// recordUsage appends one consumption event; failures are logged, never
// fatal for the request.
func (s *Server) recordUsage(c *gin.Context, kind, conversationID, model string, quantity float64, unit string, cost float64) {
	event := &store.UsageEvent{
		Kind: kind, Model: model, Quantity: quantity, Unit: unit, CostUSD: cost,
	}
	if conversationID != "" {
		if id, err := uuid.Parse(conversationID); err == nil {
			event.ConversationID = &id
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.store.RecordUsage(ctx, event); err != nil {
		s.log.Warn().Err(err).Str("kind", kind).Msg("record usage failed")
	}
}

// contextDeadline is a tiny helper so errors.Is compares a deadline.
func contextDeadline() error { return errDeadline }

var errDeadline = errors.New("context deadline exceeded")

// handleGetVoiceSettings is the public feed: the chat uses it to show
// or hide the voice controls.
func (s *Server) handleGetVoiceSettings(c *gin.Context) {
	settings, err := s.store.GetVoiceSettings(c.Request.Context())
	if err != nil {
		internalError(c, s.log, err, "voice settings")
		return
	}
	c.JSON(http.StatusOK, settings)
}

type voiceSettingsBody struct {
	Enabled *bool   `json:"enabled"`
	VoiceID *string `json:"voice_id"`
}

// handleUpdateVoiceSettings is the administration endpoint.
func (s *Server) handleUpdateVoiceSettings(c *gin.Context) {
	var body voiceSettingsBody
	if err := c.ShouldBindJSON(&body); err != nil {
		badRequest(c, "invalid body: "+err.Error())
		return
	}
	if body.VoiceID != nil && *body.VoiceID != "" &&
		*body.VoiceID != voice.VoiceStella && *body.VoiceID != voice.VoiceTide {
		badRequest(c, "voice_id must be stella or tide")
		return
	}
	settings, err := s.store.UpdateVoiceSettings(c.Request.Context(), body.Enabled, body.VoiceID)
	if err != nil {
		internalError(c, s.log, err, "update voice settings")
		return
	}
	c.JSON(http.StatusOK, settings)
}

// handleGetUsage returns the consumption aggregates: per service, per
// llm model, and the overall total. hours=0 means all history.
func (s *Server) handleGetUsage(c *gin.Context) {
	hours := 0
	if raw := c.Query("hours"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 0 {
			hours = v
		}
	}
	since := time.Unix(0, 0).UTC()
	if hours > 0 {
		since = time.Now().Add(-time.Duration(hours) * time.Hour)
	}

	totals, err := s.store.UsageSince(c.Request.Context(), since)
	if err != nil {
		internalError(c, s.log, err, "usage totals")
		return
	}
	byModel, err := s.store.UsageByModel(c.Request.Context(), since)
	if err != nil {
		internalError(c, s.log, err, "usage by model")
		return
	}
	total, err := s.store.UsageTotal(c.Request.Context(), since)
	if err != nil {
		internalError(c, s.log, err, "usage total")
		return
	}
	if totals == nil {
		totals = []store.UsageTotals{}
	}
	if byModel == nil {
		byModel = []store.UsageByModel{}
	}
	c.JSON(http.StatusOK, gin.H{
		"since":    since,
		"totals":   totals,
		"by_model": byModel,
		"total":    total,
	})
}
