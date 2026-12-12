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

type APIError struct {
	Status  int
	Code    string
	Message string
}

var (
	ErrConflict        = APIError{Status: http.StatusConflict, Code: "CONFLICT", Message: "resource changed concurrently; retry request"}
	ErrInvalidArgument = APIError{
		Status:  http.StatusBadRequest,
		Code:    "INVALID_ARGUMENT",
		Message: "invalid request",
	}
	ErrNotFound = APIError{
		Status:  http.StatusNotFound,
		Code:    "NOT_FOUND",
		Message: "resource not found",
	}
	ErrDependencyUnavailable = APIError{
		Status:  http.StatusServiceUnavailable,
		Code:    "DEPENDENCY_UNAVAILABLE",
		Message: "required dependency is unavailable",
	}
	ErrInternal = APIError{
		Status:  http.StatusInternalServerError,
		Code:    "INTERNAL",
		Message: "internal server error",
	}
	ErrUpstream = APIError{
		Status:  http.StatusBadGateway,
		Code:    "UPSTREAM_ERROR",
		Message: "model request failed",
	}
)

// OK writes a successful API response.
func OK(c *gin.Context, message string, data any) {
	c.JSON(http.StatusOK, Envelope{
		Success: true,
		Code:    "OK",
		Message: message,
		Data:    data,
	})
}

// Fail writes a public error without exposing internal implementation details.
func Fail(c *gin.Context, apiErr APIError, data any) {
	c.JSON(apiErr.Status, Envelope{
		Success: false,
		Code:    apiErr.Code,
		Message: apiErr.Message,
		Data:    data,
	})
}
