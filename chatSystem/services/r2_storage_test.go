package services

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"techguild-chat/config"
)

func TestStorageEndpoint_CloudflareR2Default(t *testing.T) {
	svc := &fileService{cfg: &config.Config{
		R2AccountID:       "acct123",
		R2AccessKeyID:     "key",
		R2AccessKeySecret: "secret",
		R2BucketName:      "chat-files",
	}}

	if !svc.r2Configured() {
		t.Fatal("expected R2 config to be valid")
	}
	scheme, host, err := svc.storageEndpoint()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if scheme != "https" || host != "acct123.r2.cloudflarestorage.com" {
		t.Fatalf("got %s://%s, want https://acct123.r2.cloudflarestorage.com", scheme, host)
	}
	if got := svc.storageRegion(); got != "auto" {
		t.Fatalf("got region %q, want auto", got)
	}
}

func TestStorageEndpoint_AWSS3ByRegion(t *testing.T) {
	svc := &fileService{cfg: &config.Config{
		R2Region:          "ap-south-1",
		R2AccessKeyID:     "AKIAEXAMPLE",
		R2AccessKeySecret: "secret",
		R2BucketName:      "techguild-chat-files",
	}}

	if !svc.r2Configured() {
		t.Fatal("expected AWS S3 config to be valid without R2_ACCOUNT_ID")
	}
	scheme, host, err := svc.storageEndpoint()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if scheme != "https" || host != "s3.ap-south-1.amazonaws.com" {
		t.Fatalf("got %s://%s, want https://s3.ap-south-1.amazonaws.com", scheme, host)
	}
	if got := svc.storageRegion(); got != "ap-south-1" {
		t.Fatalf("got region %q, want ap-south-1", got)
	}
}

func TestPutR2Object_CustomEndpointAndRegionSigV4(t *testing.T) {
	var gotPath, gotAuth, gotContentType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			t.Errorf("expected PUT, got %s", r.Method)
		}
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotContentType = r.Header.Get("Content-Type")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	svc := &fileService{cfg: &config.Config{
		R2Endpoint:        srv.URL,
		R2Region:          "ap-south-1",
		R2AccessKeyID:     "AKIAEXAMPLE",
		R2AccessKeySecret: "secret",
		R2BucketName:      "techguild-chat-files",
	}}

	if err := svc.putR2Object(context.Background(), "chats/dm-1/test.pdf", []byte("%PDF-1.4"), "application/pdf"); err != nil {
		t.Fatalf("putR2Object failed: %v", err)
	}
	if gotPath != "/techguild-chat-files/chats/dm-1/test.pdf" {
		t.Fatalf("unexpected path: %q", gotPath)
	}
	if !strings.Contains(gotAuth, "/ap-south-1/s3/aws4_request") {
		t.Fatalf("expected ap-south-1 SigV4 scope in Authorization header, got %q", gotAuth)
	}
	if gotContentType != "application/pdf" {
		t.Fatalf("unexpected content-type: %q", gotContentType)
	}
}
