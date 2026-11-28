package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
)

// internalError logs the wrapped error and answers a generic 500.
func internalError(c *gin.Context, log zerolog.Logger, err error, op string) {
	log.Error().Str("request_id", requestIDFrom(c)).
		Str("op", op).
		Err(err).
		Msg("request failed")
	c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
}
