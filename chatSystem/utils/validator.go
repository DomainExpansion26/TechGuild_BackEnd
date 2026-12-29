package utils

import (
	"errors"
	"fmt"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
)

var (
	ErrFileTypeNotAllowed = errors.New("file type not allowed: must be one of .pdf, .xml, .doc, .docx, .md")
	ErrFileSizeExceeded   = errors.New("file size exceeds maximum allowed limit")
	ErrEmptyFile          = errors.New("file cannot be empty")
)

// AllowedFileExtensions contains the allowed extensions specified in the specification (pdf, xml, docs, .md)
var AllowedFileExtensions = map[string]bool{
	".pdf":  true,
	".xml":  true,
	".doc":  true,
	".docx": true,
	".md":   true,
}

// AllowedMIMETypes contains allowed MIME types for validation
var AllowedMIMETypes = map[string]bool{
	"application/pdf":    true,
	"application/xml":    true,
	"text/xml":           true,
	"application/msword": true,
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document": true,
	"application/zip":          true,
	"text/markdown":            true,
	"text/plain":               true,
	"application/octet-stream": true, // fallback
}

// allowedExtensionMIMETypes maps each allowed extension to MIME types accepted by sniffing or declaration.
var allowedExtensionMIMETypes = map[string]map[string]bool{
	".pdf":  {"application/pdf": true},
	".xml":  {"application/xml": true, "text/xml": true, "text/plain": true},
	".doc":  {"application/msword": true, "application/octet-stream": true},
	".docx": {"application/vnd.openxmlformats-officedocument.wordprocessingml.document": true, "application/zip": true, "application/octet-stream": true},
	".md":   {"text/markdown": true, "text/plain": true},
}

// ValidateFile checks whether the given filename and size conform to requirements
func ValidateFile(filename string, sizeBytes int64, maxSizeBytes int64) error {
	if sizeBytes <= 0 {
		return ErrEmptyFile
	}

	if maxSizeBytes > 0 && sizeBytes > maxSizeBytes {
		return fmt.Errorf("%w: max %d bytes, got %d bytes", ErrFileSizeExceeded, maxSizeBytes, sizeBytes)
	}

	ext := strings.ToLower(filepath.Ext(filename))
	if !AllowedFileExtensions[ext] {
		return fmt.Errorf("%w: extension '%s'", ErrFileTypeNotAllowed, ext)
	}

	return nil
}

// ValidateFileContent validates the actual content size and sniffs the MIME type against the extension.
func ValidateFileContent(filename string, content []byte, maxSizeBytes int64) (string, error) {
	if err := ValidateFile(filename, int64(len(content)), maxSizeBytes); err != nil {
		return "", err
	}

	detected := http.DetectContentType(content)
	mediaType, _, err := mime.ParseMediaType(detected)
	if err != nil {
		mediaType = strings.ToLower(strings.TrimSpace(strings.Split(detected, ";")[0]))
	}
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}

	ext := strings.ToLower(filepath.Ext(filename))
	if !AllowedMIMETypes[mediaType] || !allowedExtensionMIMETypes[ext][mediaType] {
		return "", fmt.Errorf("%w: detected MIME type '%s' does not match extension '%s'", ErrFileTypeNotAllowed, mediaType, ext)
	}

	return mediaType, nil
}

// ValidateDeclaredMIMEType checks a client-declared MIME type for metadata-only flows where content is unavailable.
func ValidateDeclaredMIMEType(filename, contentType string) error {
	contentType = strings.TrimSpace(contentType)
	if contentType == "" {
		return nil
	}

	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		mediaType = strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	}
	ext := strings.ToLower(filepath.Ext(filename))
	if !AllowedMIMETypes[mediaType] || !allowedExtensionMIMETypes[ext][mediaType] {
		return fmt.Errorf("%w: content type '%s' does not match extension '%s'", ErrFileTypeNotAllowed, mediaType, ext)
	}
	return nil
}

// VirusScanHook is a pluggable virus scanning interface.
type VirusScanHook interface {
	ScanFile(filename string, content []byte) (isClean bool, threatDetails string, err error)
}
