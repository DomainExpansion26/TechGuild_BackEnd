package utils

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestValidateFile_AllowedExtensions(t *testing.T) {
	allowedFiles := []string{
		"contract.pdf",
		"architecture.xml",
		"proposal.doc",
		"documentation.docx",
		"README.md",
		"SPEC.MD",
	}

	for _, fname := range allowedFiles {
		err := ValidateFile(fname, 1024, 10*1024*1024)
		if err != nil {
			t.Errorf("expected file %s to be valid, got: %v", fname, err)
		}
	}
}

func TestValidateFile_DisallowedExtensions(t *testing.T) {
	disallowedFiles := []string{
		"malware.exe",
		"script.sh",
		"data.zip",
		"photo.jpg",
		"audio.mp3",
		"video.mp4",
	}

	for _, fname := range disallowedFiles {
		err := ValidateFile(fname, 1024, 10*1024*1024)
		if err == nil {
			t.Errorf("expected file %s to be rejected", fname)
		}
		if !errors.Is(err, ErrFileTypeNotAllowed) {
			t.Errorf("expected ErrFileTypeNotAllowed for %s, got: %v", fname, err)
		}
	}
}

func TestValidateFile_SizeExceeded(t *testing.T) {
	err := ValidateFile("doc.pdf", 20*1024*1024, 10*1024*1024)
	if err == nil {
		t.Fatal("expected error when file size exceeds limit")
	}
	if !errors.Is(err, ErrFileSizeExceeded) {
		t.Fatalf("expected ErrFileSizeExceeded, got: %v", err)
	}
}

func TestValidateFile_EmptyFile(t *testing.T) {
	err := ValidateFile("doc.pdf", 0, 10*1024*1024)
	if err == nil {
		t.Fatal("expected error for 0-byte file")
	}
	if !errors.Is(err, ErrEmptyFile) {
		t.Fatalf("expected ErrEmptyFile, got: %v", err)
	}
}

func TestValidateFileContentSniffsMIMEAndActualSize(t *testing.T) {
	mediaType, err := ValidateFileContent("report.pdf", []byte("%PDF-1.7\n..."), 1024)
	if err != nil {
		t.Fatalf("expected valid PDF content, got %v", err)
	}
	if mediaType != "application/pdf" {
		t.Fatalf("expected application/pdf, got %s", mediaType)
	}

	if _, err := ValidateFileContent("report.pdf", []byte("<html><script>alert(1)</script></html>"), 1024); !errors.Is(err, ErrFileTypeNotAllowed) {
		t.Fatalf("expected MIME mismatch rejection, got %v", err)
	}

	if _, err := ValidateFileContent("doc.docx", []byte("PK\x03\x04not-really-a-zip"), 1024); err != nil {
		t.Fatalf("expected zip signature to be accepted for .docx, got %v", err)
	}

	if _, err := ValidateFileContent("notes.md", []byte("hello world"), 4); !errors.Is(err, ErrFileSizeExceeded) {
		t.Fatalf("expected actual content size to exceed limit, got %v", err)
	}
}

func TestValidateDeclaredMIMEType(t *testing.T) {
	if err := ValidateDeclaredMIMEType("report.pdf", "application/pdf"); err != nil {
		t.Fatalf("expected declared PDF MIME to pass, got %v", err)
	}
	if err := ValidateDeclaredMIMEType("report.pdf", "text/html"); !errors.Is(err, ErrFileTypeNotAllowed) {
		t.Fatalf("expected mismatched declared MIME to fail, got %v", err)
	}
	if err := ValidateDeclaredMIMEType("doc.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"); err != nil {
		t.Fatalf("expected declared DOCX MIME to pass, got %v", err)
	}
}

func startFakeClamd(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen fake clamd: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				cmd := make([]byte, len("zINSTREAM\x00"))
				if _, err := io.ReadFull(c, cmd); err != nil {
					return
				}
				var payload []byte
				for {
					var size uint32
					if err := binary.Read(c, binary.BigEndian, &size); err != nil {
						return
					}
					if size == 0 {
						break
					}
					chunk := make([]byte, size)
					if _, err := io.ReadFull(c, chunk); err != nil {
						return
					}
					payload = append(payload, chunk...)
				}
				if strings.Contains(string(payload), "EICAR") {
					_, _ = c.Write([]byte("stream: Eicar-Test-Signature FOUND\x00"))
					return
				}
				_, _ = c.Write([]byte("stream: OK\x00"))
			}(conn)
		}
	}()
	return listener.Addr().String()
}

func TestClamAVScanner(t *testing.T) {
	addr := startFakeClamd(t)
	scanner := NewClamAVScanner(addr, 2*time.Second)

	clean, details, err := scanner.ScanFile("test.pdf", []byte("%PDF-1.4 clean"))
	if err != nil || !clean || details != "" {
		t.Fatalf("expected clean scan, got clean=%v details=%q err=%v", clean, details, err)
	}

	clean, details, err = scanner.ScanFile("eicar.pdf", []byte("EICAR test file"))
	if err != nil {
		t.Fatalf("unexpected scan error: %v", err)
	}
	if clean || !strings.Contains(details, "FOUND") {
		t.Fatalf("expected infected result, got clean=%v details=%q", clean, details)
	}
}

func TestUnavailableVirusScannerFailsClosed(t *testing.T) {
	scanner := &UnavailableVirusScanner{Reason: "CLAMAV_ADDR is not configured"}
	if _, _, err := scanner.ScanFile("test.pdf", []byte("content")); err == nil {
		t.Fatal("expected unavailable scanner to reject upload")
	}
}
