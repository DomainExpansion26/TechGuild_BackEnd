package utils

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

const clamAVChunkSize = 32 * 1024

// ClamAVScanner scans uploaded bytes through a clamd INSTREAM socket.
type ClamAVScanner struct {
	Addr    string
	Timeout time.Duration
}

func NewClamAVScanner(addr string, timeout time.Duration) *ClamAVScanner {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &ClamAVScanner{Addr: strings.TrimSpace(addr), Timeout: timeout}
}

func (s *ClamAVScanner) ScanFile(filename string, content []byte) (bool, string, error) {
	if s.Addr == "" {
		return false, "", errors.New("CLAMAV_ADDR is not configured")
	}

	conn, err := net.DialTimeout("tcp", s.Addr, s.Timeout)
	if err != nil {
		return false, "", fmt.Errorf("connect to clamd: %w", err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(s.Timeout)); err != nil {
		return false, "", fmt.Errorf("set clamd deadline: %w", err)
	}

	if _, err := conn.Write([]byte("zINSTREAM\x00")); err != nil {
		return false, "", fmt.Errorf("send INSTREAM command: %w", err)
	}
	for offset := 0; offset < len(content); offset += clamAVChunkSize {
		end := offset + clamAVChunkSize
		if end > len(content) {
			end = len(content)
		}
		chunk := content[offset:end]
		var size [4]byte
		binary.BigEndian.PutUint32(size[:], uint32(len(chunk)))
		if _, err := conn.Write(size[:]); err != nil {
			return false, "", fmt.Errorf("send clamd chunk size: %w", err)
		}
		if _, err := conn.Write(chunk); err != nil {
			return false, "", fmt.Errorf("send clamd chunk: %w", err)
		}
	}
	if _, err := conn.Write([]byte{0, 0, 0, 0}); err != nil {
		return false, "", fmt.Errorf("send clamd stream terminator: %w", err)
	}

	response, err := bufio.NewReader(conn).ReadString(0)
	if err != nil && !errors.Is(err, io.EOF) {
		return false, "", fmt.Errorf("read clamd response: %w", err)
	}
	response = strings.TrimSpace(strings.TrimRight(response, "\x00"))
	if response == "" {
		return false, "", errors.New("empty response from clamd")
	}
	if strings.Contains(response, " FOUND") {
		return false, response, nil
	}
	if strings.HasSuffix(response, " OK") {
		return true, "", nil
	}
	return false, "", fmt.Errorf("clamd scan failed for %s: %s", filename, response)
}

// UnavailableVirusScanner fails closed when no scanner is configured.
type UnavailableVirusScanner struct {
	Reason string
}

func (s *UnavailableVirusScanner) ScanFile(filename string, content []byte) (bool, string, error) {
	reason := strings.TrimSpace(s.Reason)
	if reason == "" {
		reason = "virus scanner is not configured"
	}
	return false, "", errors.New(reason)
}

// DevelopmentVirusScanner is an explicit development-only fallback.
// Production file uploads must use ClamAVScanner.
type DevelopmentVirusScanner struct{}

func (s *DevelopmentVirusScanner) ScanFile(filename string, content []byte) (bool, string, error) {
	return true, "", nil
}
