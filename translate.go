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

// DefaultUserAgent is the User-Agent header used when none is given.
const DefaultUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

type Translation struct {
	Text string `json:"text"`          // translated text
	POS  string `json:"pos,omitempty"` // part of speech breakdown
	Def  string `json:"def,omitempty"` // definitions
}

type Options struct {
	Backend   string
	Host      string
	ProxyURL  string
	UserAgent string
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

	client := http.DefaultClient
	if opts.ProxyURL != "" {
		proxy, err := url.Parse(opts.ProxyURL)
		if err != nil {
			return nil, fmt.Errorf("invalid proxy url: %w", err)
		}
		client = &http.Client{
			Transport: &http.Transport{Proxy: http.ProxyURL(proxy)},
		}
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

func do(client *http.Client, req *http.Request, userAgent string) ([]byte, error) {
	req.Header.Set("User-Agent", userAgent)

	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close() //nolint:errcheck

	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status: %s", res.Status)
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

	// response: [["translated line", ...],["detected lang", ...]]
	var data [][]string
	if err = json.Unmarshal(body, &data); err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data[0]) == 0 {
		return nil, errors.New("translation not found")
	}
	for i, line := range data[0] {
		data[0][i] = html.UnescapeString(line)
	}

	return &Translation{Text: strings.Join(data[0], "\n")}, nil
}

func translateDict(client *http.Client, srcLangCode, dstLangCode, message string, opts Options) (*Translation, error) {
	translation := new(Translation)

	urlStr := fmt.Sprintf(textURLFmt, opts.Host, srcLangCode, dstLangCode, url.QueryEscape(message))
	req, err := http.NewRequest(http.MethodGet, urlStr, nil)
	if err != nil {
		return nil, err
	}

	body, err := do(client, req, opts.UserAgent)
	if err != nil {
		return nil, err
	}

	var data []any
	if err = json.Unmarshal(body, &data); err != nil {
		return nil, err
	}

	if len(data) <= 0 {
		return nil, errors.New("translation not found")
	}

	// translated text = data[0]
	for _, line := range data[0].([]any) {
		translatedLine := line.([]any)[0]
		translation.Text += translatedLine.(string)
	}

	// part of speech = data[1]
	if len(data) > 1 && data[1] != nil {
		for _, partOfSpeeches := range data[1].([]any) {
			partOfSpeeches := partOfSpeeches.([]any)
			pos := partOfSpeeches[0]
			translation.POS += fmt.Sprintf("[%v]\n", pos)
			for _, words := range partOfSpeeches[2].([]any) {
				words := words.([]any)
				dstWord := words[0]
				translation.POS += fmt.Sprintf("\t%v:", dstWord)
				firstWord := true
				for _, word := range words[1].([]any) {
					if firstWord {
						translation.POS += fmt.Sprintf(" %v", word)
						firstWord = false
					} else {
						translation.POS += fmt.Sprintf(", %v", word)
					}
				}
				translation.POS += "\n"
			}
		}
	}

	// definitions = data[12]
	if len(data) >= 13 && data[12] != nil {
		for _, definitions := range data[12].([]any) {
			definitions := definitions.([]any)
			pos := definitions[0]
			translation.Def += fmt.Sprintf("[%v]\n", pos)
			for _, sentences := range definitions[1].([]any) {
				sentences := sentences.([]any)
				def := sentences[0]
				translation.Def += fmt.Sprintf("\t- %v\n", def)
				if len(sentences) >= 3 && sentences[2] != nil {
					example := sentences[2]
					translation.Def += fmt.Sprintf("\t\t\"%v\"\n", example)
				}
			}
		}
	}

	return translation, nil
}
