package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"slices"
	"strings"
)

func main() {
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "gtr - translate text from the command line using Google Translate")
		fmt.Fprintln(os.Stderr, "\nUsage:")
		fmt.Fprintln(os.Stderr, "  gtr [flags] <text to translate>")
		fmt.Fprintln(os.Stderr, "  <text> | gtr [flags]")
		fmt.Fprintln(os.Stderr, "\nExamples:")
		fmt.Fprintln(os.Stderr, "  gtr 猫")
		fmt.Fprintln(os.Stderr, "  gtr -t ja cat")
		fmt.Fprintln(os.Stderr, "  gtr -f ja -t en 猫")
		fmt.Fprintln(os.Stderr, "  echo 猫 | gtr")
		fmt.Fprintln(os.Stderr, "  gtr -codes")
		fmt.Fprintln(os.Stderr, "\nFlags:")
		flag.PrintDefaults()
	}

	from := flag.String("f", "auto", "source language code, or 'auto' to detect (see -codes)")
	to := flag.String("t", "en", "target language code (see -codes)")
	codes := flag.Bool("codes", false, "print all available language codes and exit")
	toJSON := flag.Bool("json", false, "enable json output")
	proxy := flag.String("proxy", "", "proxy URL to use for the request (e.g. http://host:port), defaults to HTTP_PROXY/HTTPS_PROXY env vars")
	backend := flag.String("backend", BackendDict, "translation backend: 'dict' (translation, parts of speech, definitions) or 'html' (Chrome page translation API, translation only). If unset, falls back to 'html' when 'dict' is blocked (403/429)")
	host := flag.String("host", "", "Google Translate API host to use (default depends on backend: translate.google.com for dict, translate-pa.googleapis.com for html)")
	userAgent := flag.String("user-agent", DefaultUserAgent, "User-Agent header to send with the request")
	timeout := flag.Duration("timeout", DefaultTimeout, "request timeout")
	flag.Parse()

	log.SetFlags(0)
	log.SetPrefix("gtr: ")

	if *codes {
		for _, lang := range slices.Sorted(maps.Keys(langCode)) {
			fmt.Println(lang+":", langCode[lang])
		}
		os.Exit(0)
	}

	message := strings.Join(flag.Args(), " ")
	if message == "" {
		if stat, err := os.Stdin.Stat(); err == nil && stat.Mode()&os.ModeCharDevice == 0 {
			b, err := io.ReadAll(os.Stdin)
			if err != nil {
				log.Fatal("read stdin: ", err)
			}
			message = string(b)
		}
	}
	message = strings.TrimSpace(message)
	if message == "" {
		log.Fatal("'<text to translate>' cannot be empty")
	}

	var ok bool
	if *from, ok = normalizeCode(*from); !ok {
		log.Fatal("invalid 'from' lang code. See '-codes'")
	}
	if *to, ok = normalizeCode(*to); !ok {
		log.Fatal("invalid 'to' lang code. See '-codes'")
	}

	opts := Options{
		Backend:   *backend,
		Host:      *host,
		ProxyURL:  *proxy,
		UserAgent: *userAgent,
		Timeout:   *timeout,
	}
	tr, err := Translate(*from, *to, message, opts)
	if err != nil && IsBlocked(err) && !isFlagSet("backend") && !isFlagSet("host") {
		log.Printf("%s backend: %v, falling back to %s backend", BackendDict, err, BackendHTML)
		opts.Backend = BackendHTML
		tr, err = Translate(*from, *to, message, opts)
	}
	if err != nil {
		log.Fatal("translate error: ", err)
	}

	if *toJSON {
		if err := json.NewEncoder(os.Stdout).Encode(tr); err != nil {
			log.Fatal("json encode error: ", err)
		}
		os.Exit(0)
	}

	fmt.Println(tr.Text)
	if tr.POS != "" {
		fmt.Println()
		fmt.Print(tr.POS)
	}
	if tr.Def != "" {
		fmt.Println()
		fmt.Print(tr.Def)
	}
}

func isFlagSet(name string) bool {
	set := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == name {
			set = true
		}
	})
	return set
}
