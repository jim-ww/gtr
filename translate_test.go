package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseDict(t *testing.T) {
	tr, err := parseDict(readFixture(t, "dict_cat.json"))
	if err != nil {
		t.Fatal(err)
	}

	if tr.Text != "猫" {
		t.Errorf("Text = %q, want %q", tr.Text, "猫")
	}
	if tr.Lang != "en" {
		t.Errorf("Lang = %q, want %q", tr.Lang, "en")
	}
	if want := "[noun]\n\t猫: cat\n"; tr.POS != want {
		t.Errorf("POS = %q, want %q", tr.POS, want)
	}
	for _, want := range []string{
		"[noun]\n\t- a small domesticated carnivorous mammal",
		"\t- short for catalytic converter.\n\t\t\"models fitted with a cat as standard\"\n",
		"[verb]\n",
		"[abbreviation]\n",
		"\t- clear air turbulence.\n",
	} {
		if !strings.Contains(tr.Def, want) {
			t.Errorf("Def does not contain %q:\n%s", want, tr.Def)
		}
	}
}

func TestParseDictMultiline(t *testing.T) {
	tr, err := parseDict(readFixture(t, "dict_lines.json"))
	if err != nil {
		t.Fatal(err)
	}

	if want := "I like cats.\nI also like dogs."; tr.Text != want {
		t.Errorf("Text = %q, want %q", tr.Text, want)
	}
	if tr.Lang != "ja" {
		t.Errorf("Lang = %q, want %q", tr.Lang, "ja")
	}
	if tr.POS != "" || tr.Def != "" {
		t.Errorf("POS = %q, Def = %q, want empty", tr.POS, tr.Def)
	}
}

func TestParseDictMalformed(t *testing.T) {
	for _, body := range []string{
		``,
		`{}`,
		`null`,
		`[]`,
		`[null]`,
		`[1, 2, 3]`,
		`[[1, [2], [null]]]`,
		`["text"]`,
	} {
		t.Run(body, func(t *testing.T) {
			if _, err := parseDict([]byte(body)); err == nil {
				t.Error("expected error")
			}
		})
	}

	// unexpected shapes in optional sections are skipped
	for _, body := range []string{
		`[[["cat"]], 5]`,
		`[[["cat"]], [5, ["noun"], ["noun", 1, 2]]]`,
		`[[["cat"]], [["noun", null, [[1, 2], ["w"], ["w", "not a list"]]]]]`,
		`[[["cat"]], null, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, [1, ["noun", 1], ["noun", [1, [], ["def", null, 5]]]]]`,
	} {
		t.Run(body, func(t *testing.T) {
			tr, err := parseDict([]byte(body))
			if err != nil {
				t.Fatal(err)
			}
			if tr.Text != "cat" {
				t.Errorf("Text = %q, want %q", tr.Text, "cat")
			}
		})
	}
}

func TestParseHTML(t *testing.T) {
	tr, err := parseHTML(readFixture(t, "html_lines.json"))
	if err != nil {
		t.Fatal(err)
	}

	if want := "I like cats.\nDogs & Cats"; tr.Text != want {
		t.Errorf("Text = %q, want %q", tr.Text, want)
	}
	if tr.Lang != "ja" {
		t.Errorf("Lang = %q, want %q", tr.Lang, "ja")
	}
}

func TestParseHTMLMalformed(t *testing.T) {
	for _, body := range []string{``, `{}`, `[]`, `[[]]`, `[[1]]`} {
		t.Run(body, func(t *testing.T) {
			if _, err := parseHTML([]byte(body)); err == nil {
				t.Error("expected error")
			}
		})
	}
}

func TestTranslateHTMLRequest(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/translateHtml" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("X-Goog-API-Key"); got != htmlAPIKey {
			t.Errorf("X-Goog-API-Key = %q", got)
		}
		if got := r.Header.Get("User-Agent"); got != "test-agent" {
			t.Errorf("User-Agent = %q", got)
		}

		body, _ := io.ReadAll(r.Body)
		var req []any
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatal(err)
		}
		if want := `[[["a \u0026lt; b","c \u0026amp; d"],"ja","en"],"wt_lib"]`; string(body) != want {
			t.Errorf("body = %s, want %s", body, want)
		}

		fmt.Fprint(w, `[["a &lt; b","c &amp; d"],["ja","ja"]]`)
	}))
	defer srv.Close()

	opts := Options{Host: srv.Listener.Addr().String(), UserAgent: "test-agent"}
	tr, err := translateHTML(srv.Client(), "ja", "en", "a < b\nc & d", opts)
	if err != nil {
		t.Fatal(err)
	}
	if want := "a < b\nc & d"; tr.Text != want {
		t.Errorf("Text = %q, want %q", tr.Text, want)
	}
}

func TestTranslateDictRequest(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/translate_a/single" || q.Get("client") != "dict-chrome-ex" ||
			q.Get("sl") != "en" || q.Get("tl") != "ja" || q.Get("q") != "a & b" {
			t.Errorf("request = %s", r.URL)
		}
		w.Write(readFixture(t, "dict_cat.json")) //nolint:errcheck
	}))
	defer srv.Close()

	opts := Options{Host: srv.Listener.Addr().String(), UserAgent: "test-agent"}
	tr, err := translateDict(srv.Client(), "en", "ja", "a & b", opts)
	if err != nil {
		t.Fatal(err)
	}
	if tr.Text != "猫" {
		t.Errorf("Text = %q, want %q", tr.Text, "猫")
	}
}

func TestIsBlocked(t *testing.T) {
	for code, want := range map[int]bool{
		http.StatusForbidden:           true,
		http.StatusTooManyRequests:     true,
		http.StatusInternalServerError: false,
		http.StatusNotFound:            false,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
		}))
		req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
		_, err := do(srv.Client(), req, "test-agent")
		srv.Close()

		var se *StatusError
		if !errors.As(err, &se) || se.Code != code {
			t.Errorf("%d: err = %v, want StatusError", code, err)
		}
		if got := IsBlocked(fmt.Errorf("wrapped: %w", err)); got != want {
			t.Errorf("%d: IsBlocked = %v, want %v", code, got, want)
		}
	}

	if IsBlocked(errors.New("other")) {
		t.Error("IsBlocked(other) = true")
	}
}

func TestTranslateUnknownBackend(t *testing.T) {
	if _, err := Translate("en", "ja", "cat", Options{Backend: "nope"}); err == nil {
		t.Error("expected error")
	}
}

func TestNormalizeCode(t *testing.T) {
	for in, want := range map[string]string{
		"en":       "en",
		"EN":       "en",
		" ja ":     "ja",
		"zh-cn":    "zh-CN",
		"ZH-tw":    "zh-TW",
		"mni-mtei": "mni-Mtei",
		"auto":     "auto",
	} {
		got, ok := normalizeCode(in)
		if !ok || got != want {
			t.Errorf("normalizeCode(%q) = %q, %v, want %q", in, got, ok, want)
		}
	}

	for _, in := range []string{"", "xx", "zh"} {
		if got, ok := normalizeCode(in); ok {
			t.Errorf("normalizeCode(%q) = %q, want invalid", in, got)
		}
	}
}
