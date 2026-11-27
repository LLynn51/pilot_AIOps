package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// Envelope is the stable JSON shape returned by Pilot APIs.
type Envelope struct {
	Success bool   `json:"success"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// OK writes a successful API response.
func OK(c *gin.Context, message string, data any) {
	c.JSON(http.StatusOK, Envelope{
		Success: true,
		Code:    "OK",
		Message: message,
		Data:    data,
	})
}
