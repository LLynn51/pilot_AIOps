package types

import "time"

// ChatMessage is the storage-safe representation shared by memory and HTTP.
type ChatMessage struct {
	Role      string    `json:"role"`
	Content   string    `json:"content"`
	Timestamp time.Time `json:"timestamp"`
}
