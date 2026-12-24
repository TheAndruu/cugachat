package livewire

import (
	"html"
	"regexp"
	"strings"

	xhtml "golang.org/x/net/html"
)

func unescape(s string) string { return html.UnescapeString(s) }

var blockTags = map[string]bool{"p": true, "div": true, "br": true, "li": true, "ul": true, "ol": true, "h1": true, "h2": true, "h3": true,
	"h4": true, "h5": true, "h6": true, "tr": true, "table": true, "blockquote": true, "figure": true, "figcaption": true, "section": true,
	"article": true, "pre": true, "hr": true, "header": true, "footer": true}

// plainText strips HTML, keeping paragraphs apart.
func plainText(s string) string {
	if !strings.ContainsAny(s, "<&") {
		return cleanSpace(s)
	}
	var b strings.Builder
	z := xhtml.NewTokenizer(strings.NewReader(s))
	hidden := 0
	for {
		switch z.Next() {
		case xhtml.ErrorToken:
			return cleanSpace(b.String())
		case xhtml.TextToken:
			if hidden == 0 {
				b.Write(z.Text())
			}
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
			name, _ := z.TagName()
			switch n := string(name); {
			case n == "script" || n == "style":
				hidden++
			case blockTags[n]:
				b.WriteByte('\n')
			}
		case xhtml.EndTagToken:
			name, _ := z.TagName()
			switch n := string(name); {
			case n == "script" || n == "style":
				hidden = max(0, hidden-1)
			case blockTags[n]:
				b.WriteByte('\n')
			}
		}
	}
}

// cleanSpace tidies spacing within lines and drops empty lines. It also
// unescapes entities once more, as some feeds escape their text twice.
func cleanSpace(s string) string {
	var out []string
	for line := range strings.SplitSeq(unescape(s), "\n") {
		if line = oneLine(line); line != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// shorten cuts s to at most n characters, at a word where possible.
func shorten(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	cut := string(r[:n-1])
	if i := strings.LastIndexAny(cut, " \n"); i > len(cut)*2/3 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " \n,;:.") + "…"
}

var (
	mdLinkRe = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	urlRe    = regexp.MustCompile(`\(?https?://\S+`)
	mdMarkRe = regexp.MustCompile("(?m)(\\*\\*|__|`|^#+ |^[-*] )")
)

// cleanProse makes a model's text plain: the feed shows it as is, and any
// link in it would be the model's own invention.
func cleanProse(s string) string {
	s = mdLinkRe.ReplaceAllString(s, "$1")
	s = urlRe.ReplaceAllString(s, "")
	s = mdMarkRe.ReplaceAllString(s, "")
	return oneLine(s)
}
