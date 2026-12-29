package controllers

import (
	"log"

	"github.com/danielgtaylor/huma/v2"
)

// internalServerError logs the underlying error server-side and returns a generic client response.
func internalServerError(err error) error {
	log.Printf("[ChatAPI] Internal server error: %v", err)
	return huma.Error500InternalServerError("Internal server error")
}
