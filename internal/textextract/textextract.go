// Package textextract pulls plain text out of uploaded or fetched documents.
package textextract

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"
)

// MaxChars caps extracted text so one document can't blow out a context window.
const MaxChars = 200_000

var ErrNoText = errors.New("no extractable text (scanned PDFs need OCR, which isn't supported)")

// PDF extracts text from a PDF (best effort; no OCR).
func PDF(data []byte) (text string, err error) {
	defer func() {
		if r := recover(); r != nil { // the parser panics on some malformed files
			err = fmt.Errorf("unreadable PDF: %v", r)
		}
	}()
	r, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("unreadable PDF: %w", err)
	}
	rd, err := r.GetPlainText()
	if err != nil {
		return "", fmt.Errorf("unreadable PDF: %w", err)
	}
	b, err := io.ReadAll(io.LimitReader(rd, MaxChars*4))
	if err != nil {
		return "", err
	}
	text = Clean(string(b))
	if strings.TrimSpace(text) == "" {
		return "", ErrNoText
	}
	return text, nil
}

// PlainText validates UTF-8 text files and normalizes them.
func PlainText(data []byte) (string, error) {
	if !utf8.Valid(data) {
		return "", errors.New("file is not UTF-8 text")
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return "", errors.New("file looks binary")
	}
	return Clean(string(data)), nil
}

// Clean collapses runs of blank lines and truncates to MaxChars.
func Clean(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var b strings.Builder
	blank := 0
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimRight(line, " \t")
		if line == "" {
			blank++
			if blank > 1 {
				continue
			}
		} else {
			blank = 0
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return Truncate(strings.TrimSpace(b.String()), MaxChars)
}

// Truncate cuts s to at most n bytes on a rune boundary, marking the cut.
func Truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n\n[…truncated]"
}
