package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const textURLFmt = "https://%s/translate_a/single?client=dict-chrome-ex&dt=t&dt=bd&dt=md&dt=ex&sl=%s&tl=%s&q=%s"

const htmlURLFmt = "https://%s/v1/translateHtml"

// htmlAPIKey is the public API key Chrome uses for its built-in page translation.
const htmlAPIKey = "AIzaSyATBXajvzQLTDHEQbcpq0Ihe0vWDHmO520"

// Backends.
const (
	BackendDict = "dict" // translate_a/single: translation, parts of speech, definitions
	BackendHTML = "html" // translateHtml (Chrome page translation): translation only
)

// DefaultHosts maps each backend to the host used when none is given.
var DefaultHosts = map[string]string{
	BackendDict: "translate.google.com",
	BackendHTML: "translate-pa.googleapis.com",
}

// DefaultTimeout is the request timeout used when none is given.
const DefaultTimeout = 15 * time.Second

// DefaultUserAgent is the User-Agent header used when none is given.
const DefaultUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

type Translation struct {
	Text string `json:"text"`           // translated text
	Lang string `json:"lang,omitempty"` // detected source language
	POS  string `json:"pos,omitempty"`  // part of speech breakdown
	Def  string `json:"def,omitempty"`  // definitions
}

type Options struct {
	Backend   string
	Host      string
	ProxyURL  string
	UserAgent string
	Timeout   time.Duration
}

func Translate(srcLangCode, dstLangCode, message string, opts Options) (*Translation, error) {
	if opts.Backend == "" {
		opts.Backend = BackendDict
	}
	if opts.Host == "" {
		opts.Host = DefaultHosts[opts.Backend]
	}
	if opts.UserAgent == "" {
		opts.UserAgent = DefaultUserAgent
	}

	if opts.Timeout == 0 {
		opts.Timeout = DefaultTimeout
	}

	client := &http.Client{Timeout: opts.Timeout}
	if opts.ProxyURL != "" {
		proxy, err := url.Parse(opts.ProxyURL)
		if err != nil {
			return nil, fmt.Errorf("invalid proxy url: %w", err)
		}
		client.Transport = &http.Transport{Proxy: http.ProxyURL(proxy)}
	}

	switch opts.Backend {
	case BackendDict:
		return translateDict(client, srcLangCode, dstLangCode, message, opts)
	case BackendHTML:
		return translateHTML(client, srcLangCode, dstLangCode, message, opts)
	default:
		return nil, fmt.Errorf("unknown backend: %q", opts.Backend)
	}
}

// StatusError is returned when the API responds with a non-200 status.
type StatusError struct {
	Code   int
	Status string
}

func (e *StatusError) Error() string { return "unexpected status: " + e.Status }

// IsBlocked reports whether err means the API refused the request (403 or 429).
func IsBlocked(err error) bool {
	var se *StatusError
	return errors.As(err, &se) && (se.Code == http.StatusForbidden || se.Code == http.StatusTooManyRequests)
}

func do(client *http.Client, req *http.Request, userAgent string) ([]byte, error) {
	req.Header.Set("User-Agent", userAgent)

	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close() //nolint:errcheck

	if res.StatusCode != http.StatusOK {
		return nil, &StatusError{Code: res.StatusCode, Status: res.Status}
	}

	return io.ReadAll(res.Body)
}

func translateHTML(client *http.Client, srcLangCode, dstLangCode, message string, opts Options) (*Translation, error) {
	// translateHtml collapses newlines, so send each line separately
	lines := strings.Split(message, "\n")
	for i, line := range lines {
		lines[i] = html.EscapeString(line)
	}
	payload, err := json.Marshal([]any{[]any{lines, srcLangCode, dstLangCode}, "wt_lib"})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest(http.MethodPost, fmt.Sprintf(htmlURLFmt, opts.Host), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json+protobuf")
	req.Header.Set("X-Goog-API-Key", htmlAPIKey)

	body, err := do(client, req, opts.UserAgent)
	if err != nil {
		return nil, err
	}
	return parseHTML(body)
}

// parseHTML parses a translateHtml response.
func parseHTML(body []byte) (*Translation, error) {
	// response: [["translated line", ...],["detected lang", ...]]
	var data [][]string
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data[0]) == 0 {
		return nil, errors.New("translation not found")
	}
	for i, line := range data[0] {
		data[0][i] = html.UnescapeString(line)
	}

	translation := &Translation{Text: strings.Join(data[0], "\n")}
	if len(data) > 1 && len(data[1]) > 0 {
		translation.Lang = data[1][0]
	}
	return translation, nil
}

func translateDict(client *http.Client, srcLangCode, dstLangCode, message string, opts Options) (*Translation, error) {
	urlStr := fmt.Sprintf(textURLFmt, opts.Host, srcLangCode, dstLangCode, url.QueryEscape(message))
	req, err := http.NewRequest(http.MethodGet, urlStr, nil)
	if err != nil {
		return nil, err
	}

	body, err := do(client, req, opts.UserAgent)
	if err != nil {
		return nil, err
	}

	return parseDict(body)
}

// at returns v[i] if v is a JSON array long enough, nil otherwise.
func at(v any, i int) any {
	a, ok := v.([]any)
	if !ok || i < 0 || i >= len(a) {
		return nil
	}
	return a[i]
}

func list(v any) []any {
	a, _ := v.([]any)
	return a
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// parseDict parses a translate_a/single response.
func parseDict(body []byte) (*Translation, error) {
	var data any
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, err
	}

	translation := new(Translation)

	// translated text = data[0][*][0]
	for _, line := range list(at(data, 0)) {
		translation.Text += str(at(line, 0))
	}
	if translation.Text == "" {
		return nil, errors.New("translation not found")
	}

	// detected source language = data[2]
	translation.Lang = str(at(data, 2))

	// part of speech = data[1]: [pos, _, [[word, [translations...]], ...]]
	for _, entry := range list(at(data, 1)) {
		translation.POS += fmt.Sprintf("[%s]\n", str(at(entry, 0)))
		for _, words := range list(at(entry, 2)) {
			var backs []string
			for _, w := range list(at(words, 1)) {
				backs = append(backs, str(w))
			}
			translation.POS += fmt.Sprintf("\t%s: %s\n", str(at(words, 0)), strings.Join(backs, ", "))
		}
	}

	// definitions = data[12]: [pos, [[definition, _, example], ...]]
	for _, entry := range list(at(data, 12)) {
		translation.Def += fmt.Sprintf("[%s]\n", str(at(entry, 0)))
		for _, sentence := range list(at(entry, 1)) {
			translation.Def += fmt.Sprintf("\t- %s\n", str(at(sentence, 0)))
			if example := str(at(sentence, 2)); example != "" {
				translation.Def += fmt.Sprintf("\t\t\"%s\"\n", example)
			}
		}
	}

	return translation, nil
}
