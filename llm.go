//go:build windows

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

var httpClient = func() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	return &http.Client{Transport: tr}
}()

var retryStatus = map[int]bool{429: true, 500: true, 502: true, 503: true, 504: true}
var fatalStatus = map[int]bool{401: true, 403: true}

const maxAttempts = 3

func postChat(s *Settings, model, systemPrompt, userText string) (string, error) {
	apiKey := s.GetAPIKey()
	if apiKey == "" {
		return "", &httpError{Status: 401, Body: "missing API key"}
	}

	body, err := json.Marshal(map[string]any{
		"model":       model,
		"temperature": 0,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userText},
		},
	})
	if err != nil {
		return "", err
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(s.TimeoutSec*float64(time.Second)))
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.BaseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("User-Agent", "ghostclip/2.0-go")

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	payload, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", &httpError{Status: resp.StatusCode, Body: truncate(string(payload), 300)}
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return "", fmt.Errorf("malformed response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return "", fmt.Errorf("empty choices")
	}

	content := parsed.Choices[0].Message.Content
	var text string
	if json.Unmarshal(content, &text) == nil {
		return strings.TrimSpace(text), nil
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &parts) == nil {
		var sb strings.Builder
		for _, p := range parts {
			sb.WriteString(p.Text)
		}
		return strings.TrimSpace(sb.String()), nil
	}
	return "", fmt.Errorf("unsupported content shape")
}

type httpError struct {
	Status int
	Body   string
}

func (e *httpError) Error() string {
	return fmt.Sprintf("HTTP %d %s", e.Status, e.Body)
}

func queryLLM(s *Settings, systemPrompt, userText string) (string, string) {
	errMsg := "Request failed. See ghostclip.log"
	for _, model := range append([]string{s.Model}, s.Fallbacks...) {
		for attempt := 1; attempt <= maxAttempts; attempt++ {
			answer, err := postChat(s, model, systemPrompt, userText)
			if err == nil && answer != "" {
				return answer, ""
			}
			if err == nil {
				logf("model=%s returned empty content; next model", model)
				break
			}
			if he, ok := err.(*httpError); ok {
				logf("model=%s attempt=%d HTTP %d %s", model, attempt, he.Status, he.Body)
				if fatalStatus[he.Status] {
					shortcut := s.SetKeyHotkey
					if shortcut == "" {
						shortcut = "Ctrl+Alt+K"
					}
					return "", fmt.Sprintf("API key rejected (HTTP %d). Press %s to replace it.", he.Status, shortcut)
				}
				if !retryStatus[he.Status] {
					break
				}
				if attempt < maxAttempts {
					if he.Status == 429 {
						time.Sleep(6 * time.Second)
					} else {
						time.Sleep(time.Duration(1<<attempt) * time.Second)
					}
				}
				continue
			}
			logf("model=%s attempt=%d error: %v", model, attempt, err)
			if attempt < maxAttempts {
				time.Sleep(time.Duration(1<<attempt) * time.Second)
			}
		}
		logf("exhausted model=%s", model)
	}
	return "", errMsg
}

func truncate(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	n := 0
	for i := range s {
		if n == maxRunes {
			return s[:i]
		}
		n++
	}
	return s
}
