package xiaohongshu

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	htmlstd "html"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/sirupsen/logrus"
)

const maxSearchFailureDirectories = 50

var (
	safeRequestIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	secretQuotedPattern  = regexp.MustCompile(`(?i)(["']?(?:cookie|xsecToken|xsec_token|web_session|access_token|refresh_token)["']?\s*[:=]\s*["'])[^"']*(["'])`)
	secretBarePattern    = regexp.MustCompile(`(?i)((?:cookie|xsecToken|xsec_token|web_session|access_token|refresh_token)\s*[:=]\s*)[^\s<>&;"']+`)
	secretQueryPattern   = regexp.MustCompile(`(?i)([?&](?:xsecToken|xsec_token|web_session|access_token|refresh_token)=)[^&\s"'<>]+`)
)

type searchFailureMetadata struct {
	RequestID       string           `json:"request_id"`
	Code            string           `json:"code"`
	Stage           string           `json:"stage"`
	Retryable       bool             `json:"retryable"`
	Message         string           `json:"message"`
	Cause           string           `json:"cause,omitempty"`
	CapturedAt      string           `json:"captured_at"`
	URL             string           `json:"url"`
	KeywordSHA256   string           `json:"keyword_sha256"`
	TimingsMS       map[string]int64 `json:"timings_ms"`
	Screenshot      string           `json:"screenshot,omitempty"`
	ScreenshotError string           `json:"screenshot_error,omitempty"`
	HTML            string           `json:"html,omitempty"`
	HTMLError       string           `json:"html_error,omitempty"`
}

func searchDebugHTMLFromEnv() bool {
	value := strings.TrimSpace(os.Getenv("XHS_SEARCH_DEBUG_HTML"))
	return value == "1" || strings.EqualFold(value, "true")
}

func (s *SearchAction) captureSearchFailure(keyword, requestedURL string, searchErr *SearchError) {
	defer func() {
		if recovered := recover(); recovered != nil {
			logrus.WithField("request_id", s.requestID).Errorf("capture search diagnostics panic: %v", recovered)
		}
	}()
	if s.rawPage == nil {
		return
	}

	root := filepath.Clean(s.failureRoot)
	if root == "." || root == string(filepath.Separator) || root == "" {
		logrus.WithField("request_id", s.requestID).Error("refusing unsafe search diagnostic directory")
		return
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		logrus.WithError(err).WithField("request_id", s.requestID).Error("create search diagnostic root")
		return
	}
	if err := os.Chmod(root, 0o700); err != nil {
		logrus.WithError(err).WithField("request_id", s.requestID).Warn("set search diagnostic root permissions")
	}

	directory := filepath.Join(root, safeRequestDirectoryName(s.requestID))
	if err := os.MkdirAll(directory, 0o700); err != nil {
		logrus.WithError(err).WithField("request_id", s.requestID).Error("create search diagnostic directory")
		return
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		logrus.WithError(err).WithField("request_id", s.requestID).Warn("set search diagnostic directory permissions")
	}

	metadata := searchFailureMetadata{
		RequestID:     searchErr.RequestID,
		Code:          searchErr.Code,
		Stage:         searchErr.Stage,
		Retryable:     searchErr.Retryable,
		Message:       redactDiagnosticText(searchErr.Message, keyword),
		CapturedAt:    time.Now().UTC().Format(time.RFC3339Nano),
		URL:           URLWithoutQuery(requestedURL),
		KeywordSHA256: keywordHash(keyword),
		TimingsMS: map[string]int64{
			"queue":         s.timings.Queue.Milliseconds(),
			"browser_start": s.timings.BrowserStart.Milliseconds(),
			"navigation":    s.timings.Navigation.Milliseconds(),
			"state_ready":   s.timings.StateReady.Milliseconds(),
			"parse":         s.timings.Parse.Milliseconds(),
		},
	}
	if searchErr.Cause != nil {
		metadata.Cause = redactDiagnosticText(searchErr.Cause.Error(), keyword)
	}

	// Never reuse a page clone whose request deadline has expired. Diagnostics
	// get an independent budget while rawPage and its browser are still alive.
	diagCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	diagPage := s.rawPage.Context(diagCtx)
	png, screenshotErr := diagPage.Screenshot(false, nil)
	if screenshotErr == nil {
		if err := writePrivateFile(filepath.Join(directory, "viewport.png"), png); err == nil {
			metadata.Screenshot = "viewport.png"
		} else {
			metadata.ScreenshotError = redactDiagnosticText(err.Error(), keyword)
		}
	} else {
		metadata.ScreenshotError = redactDiagnosticText(screenshotErr.Error(), keyword)
	}
	if info, err := diagPage.Info(); err == nil && info.URL != "" {
		metadata.URL = URLWithoutQuery(info.URL)
	}

	if s.debugHTML {
		html, htmlErr := diagPage.HTML()
		if htmlErr == nil {
			html = redactSearchHTML(html, keyword)
			if err := writePrivateFile(filepath.Join(directory, "page.html"), []byte(html)); err == nil {
				metadata.HTML = "page.html"
			} else {
				metadata.HTMLError = redactDiagnosticText(err.Error(), keyword)
			}
		} else {
			metadata.HTMLError = redactDiagnosticText(htmlErr.Error(), keyword)
		}
	}

	encoded, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		logrus.WithError(err).WithField("request_id", s.requestID).Error("encode search diagnostic metadata")
		return
	}
	if err := writePrivateFile(filepath.Join(directory, "metadata.json"), encoded); err != nil {
		logrus.WithError(err).WithField("request_id", s.requestID).Error("write search diagnostic metadata")
		return
	}

	pruneSearchFailureDirectories(root, maxSearchFailureDirectories)
	logrus.WithFields(logrus.Fields{
		"request_id": s.requestID,
		"directory":  directory,
	}).Warn("saved search failure diagnostics")
}

func safeRequestDirectoryName(requestID string) string {
	if safeRequestIDPattern.MatchString(requestID) {
		return requestID
	}
	digest := sha256.Sum256([]byte(requestID))
	return hex.EncodeToString(digest[:16])
}

func keywordHash(keyword string) string {
	digest := sha256.Sum256([]byte(keyword))
	return hex.EncodeToString(digest[:])
}

// URLWithoutQuery removes query parameters, fragments, and userinfo. It is
// exported so service logs use the same redaction policy if needed.
func URLWithoutQuery(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		if index := strings.IndexAny(raw, "?#"); index >= 0 {
			return raw[:index]
		}
		return raw
	}
	parsed.RawQuery = ""
	parsed.ForceQuery = false
	parsed.Fragment = ""
	parsed.User = nil
	return parsed.String()
}

func redactSearchHTML(contents, keyword string) string {
	contents = redactDiagnosticText(contents, keyword)
	return contents
}

func redactDiagnosticText(value, keyword string) string {
	if keyword != "" {
		variants := []string{
			keyword,
			url.QueryEscape(keyword),
			url.PathEscape(keyword),
			htmlstd.EscapeString(keyword),
			unicodeEscape(keyword, false),
			unicodeEscape(keyword, true),
		}
		for _, variant := range variants {
			if variant != "" {
				value = strings.ReplaceAll(value, variant, "[REDACTED_KEYWORD]")
			}
		}
	}
	value = secretQuotedPattern.ReplaceAllString(value, `${1}[REDACTED]${2}`)
	value = secretBarePattern.ReplaceAllString(value, `${1}[REDACTED]`)
	value = secretQueryPattern.ReplaceAllString(value, `${1}[REDACTED]`)
	return value
}

func unicodeEscape(value string, upper bool) string {
	var builder strings.Builder
	for _, r := range value {
		var escaped string
		if r <= 0xffff {
			escaped = fmt.Sprintf("\\u%04x", r)
		} else {
			r -= 0x10000
			high := 0xd800 + (r >> 10)
			low := 0xdc00 + (r & 0x3ff)
			escaped = fmt.Sprintf("\\u%04x\\u%04x", high, low)
		}
		if upper {
			escaped = strings.ToUpper(escaped)
		}
		builder.WriteString(escaped)
	}
	return builder.String()
}

func writePrivateFile(path string, contents []byte) error {
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

func pruneSearchFailureDirectories(root string, keep int) {
	entries, err := os.ReadDir(root)
	if err != nil {
		logrus.WithError(err).Warn("list search diagnostic directories")
		return
	}
	type failureDirectory struct {
		path    string
		modTime time.Time
	}
	directories := make([]failureDirectory, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		directories = append(directories, failureDirectory{
			path:    filepath.Join(root, entry.Name()),
			modTime: info.ModTime(),
		})
	}
	if len(directories) <= keep {
		return
	}
	sort.Slice(directories, func(i, j int) bool {
		return directories[i].modTime.Before(directories[j].modTime)
	})
	for _, directory := range directories[:len(directories)-keep] {
		if err := os.RemoveAll(directory.path); err != nil {
			logrus.WithError(err).WithField("directory", directory.path).Warn("prune search diagnostic directory")
		}
	}
}
