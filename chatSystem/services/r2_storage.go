package services

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func (s *fileService) storageRegion() string {
	region := strings.TrimSpace(s.cfg.R2Region)
	if region == "" {
		return "auto"
	}
	return region
}

func (s *fileService) storageEndpoint() (scheme, host string, err error) {
	if raw := strings.TrimSpace(s.cfg.R2Endpoint); raw != "" {
		if !strings.Contains(raw, "://") {
			raw = "https://" + raw
		}
		parsed, parseErr := url.Parse(raw)
		if parseErr != nil || parsed.Host == "" {
			return "", "", fmt.Errorf("invalid R2_ENDPOINT: %q", s.cfg.R2Endpoint)
		}
		if parsed.Scheme != "https" && parsed.Scheme != "http" {
			return "", "", fmt.Errorf("unsupported R2_ENDPOINT scheme: %q", parsed.Scheme)
		}
		return parsed.Scheme, parsed.Host, nil
	}
	if accountID := strings.TrimSpace(s.cfg.R2AccountID); accountID != "" {
		return "https", fmt.Sprintf("%s.r2.cloudflarestorage.com", accountID), nil
	}
	if region := s.storageRegion(); region != "auto" {
		return "https", fmt.Sprintf("s3.%s.amazonaws.com", region), nil
	}
	return "", "", fmt.Errorf("storage endpoint is not configured: set R2_ACCOUNT_ID (Cloudflare R2), R2_REGION (AWS S3), or R2_ENDPOINT")
}

func (s *fileService) hasEndpointInput() bool {
	return strings.TrimSpace(s.cfg.R2Endpoint) != "" ||
		strings.TrimSpace(s.cfg.R2AccountID) != "" ||
		(strings.TrimSpace(s.cfg.R2Region) != "" && s.storageRegion() != "auto")
}

func (s *fileService) r2Configured() bool {
	return s.hasEndpointInput() &&
		strings.TrimSpace(s.cfg.R2AccessKeyID) != "" &&
		strings.TrimSpace(s.cfg.R2AccessKeySecret) != "" &&
		strings.TrimSpace(s.cfg.R2BucketName) != ""
}

func (s *fileService) r2PartiallyConfigured() bool {
	return strings.TrimSpace(s.cfg.R2Endpoint) != "" ||
		strings.TrimSpace(s.cfg.R2AccountID) != "" ||
		strings.TrimSpace(s.cfg.R2AccessKeyID) != "" ||
		strings.TrimSpace(s.cfg.R2AccessKeySecret) != ""
}

func (s *fileService) r2CanonicalURI(objectKey string) string {
	return (&url.URL{Path: "/" + strings.TrimSpace(s.cfg.R2BucketName) + "/" + objectKey}).EscapedPath()
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(data))
	return h.Sum(nil)
}

func r2SigningKey(secret, dateStamp, region string) []byte {
	kDate := hmacSHA256([]byte("AWS4"+secret), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, "s3")
	return hmacSHA256(kService, "aws4_request")
}

func r2Signature(secret, dateStamp, region, stringToSign string) string {
	return hex.EncodeToString(hmacSHA256(r2SigningKey(secret, dateStamp, region), stringToSign))
}

func r2StringToSign(dateStamp, amzDate, region, canonicalRequest string) string {
	return fmt.Sprintf("AWS4-HMAC-SHA256\n%s\n%s/%s/s3/aws4_request\n%s", amzDate, dateStamp, region, sha256Hex([]byte(canonicalRequest)))
}

func (s *fileService) putR2Object(ctx context.Context, objectKey string, content []byte, contentType string) error {
	if !s.r2Configured() {
		return fmt.Errorf("storage credentials are not configured")
	}

	scheme, host, err := s.storageEndpoint()
	if err != nil {
		return err
	}
	region := s.storageRegion()
	canonicalURI := s.r2CanonicalURI(objectKey)
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	payloadHash := sha256Hex(content)
	canonicalHeaders := fmt.Sprintf("host:%s\nx-amz-content-sha256:%s\nx-amz-date:%s\n", host, payloadHash, amzDate)
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"
	canonicalRequest := fmt.Sprintf("PUT\n%s\n\n%s\n%s\n%s", canonicalURI, canonicalHeaders, signedHeaders, payloadHash)
	stringToSign := r2StringToSign(dateStamp, amzDate, region, canonicalRequest)
	signature := r2Signature(s.cfg.R2AccessKeySecret, dateStamp, region, stringToSign)
	authorization := fmt.Sprintf(
		"AWS4-HMAC-SHA256 Credential=%s/%s/%s/s3/aws4_request, SignedHeaders=%s, Signature=%s",
		s.cfg.R2AccessKeyID, dateStamp, region, signedHeaders, signature,
	)

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, scheme+"://"+host+canonicalURI, bytes.NewReader(content))
	if err != nil {
		return fmt.Errorf("create storage upload request: %w", err)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	req.Header.Set("Authorization", authorization)

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("upload to object storage: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("object storage upload failed with status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}
