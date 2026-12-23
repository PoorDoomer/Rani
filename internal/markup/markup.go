// Package markup implements a strict, deterministic post formatter.
// Every character of user input is HTML-escaped first; only allowlisted
// semantic markup (greentext, quote links, spoilers, safe links) is emitted.
package markup

import (
	"html"
	"regexp"
	"strings"
	"unicode"
)

var (
	reQuote   = regexp.MustCompile(`&gt;&gt;(\d{1,12})`)
	reSpoiler = regexp.MustCompile(`%%(.+?)%%`)
	reURL     = regexp.MustCompile(`https?://[^\s<]+`)
)

// Render converts raw anonymous post text into safe HTML.
func Render(raw string) string {
	// Normalize line endings and strip NUL / control chars except newlines and tabs.
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	var clean strings.Builder
	for _, r := range raw {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) {
			clean.WriteRune(r)
		}
	}
	escaped := html.EscapeString(clean.String())
	escaped = reQuote.ReplaceAllString(escaped, `<a class="quotelink" href="#p$1" data-quote="$1">&gt;&gt;$1</a>`)
	escaped = reSpoiler.ReplaceAllString(escaped, `<span class="spoiler" data-spoiler="1">$1</span>`)
	if strings.Contains(escaped, "http") {
		escaped = reURL.ReplaceAllStringFunc(escaped, func(u string) string {
			// Do not linkify URLs that are already inside an attribute value.
			if strings.HasPrefix(u, "http") && !strings.ContainsAny(u, `"'<>`) {
				return `<a class="extlink" href="` + u + `" rel="nofollow noopener noreferrer" target="_blank">` + u + `</a>`
			}
			return u
		})
	}
	lines := strings.Split(escaped, "\n")
	for i, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		if strings.HasPrefix(trimmed, "&gt;") && !strings.HasPrefix(trimmed, "&gt;&gt;") {
			lines[i] = `<span class="greentext">` + line + `</span>`
		} else {
			lines[i] = line
		}
	}
	return strings.Join(lines, "<br>")
}

// Plain strips HTML and collapses whitespace (for meta descriptions / search).
func Plain(s string) string {
	s = strings.ReplaceAll(s, "<br>", " ")
	s = regexp.MustCompile(`<[^>]+>`).ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	return strings.Join(strings.Fields(s), " ")
}

var arabicFold = strings.NewReplacer(
	"أ", "ا", "إ", "ا", "آ", "ا", "ٱ", "ا",
	"ة", "ه", "ى", "ي", "ؤ", "و", "ئ", "ي",
	"٠", "0", "١", "1", "٢", "2", "٣", "3", "٤", "4",
	"٥", "5", "٦", "6", "٧", "7", "٨", "8", "٩", "9",
)

// Normalize folds Arabic orthography and lowercases Latin/Arabizi text.
func Normalize(s string) string {
	s = arabicFold.Replace(s)
	var b strings.Builder
	for _, r := range s {
		if unicode.Is(unicode.Mn, r) { // strip tashkeel / diacritics
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// SearchVariants expands common Arabizi digits into Arabic letters so a query
// like "da7k" can match Darija/Arabic content and vice versa.
func SearchVariants(q string) []string {
	q = Normalize(q)
	if q == "" {
		return nil
	}
	out := []string{q}
	repl := strings.NewReplacer("3", "ع", "7", "ح", "9", "ق", "5", "خ", "2", "ء")
	if v := repl.Replace(q); v != q {
		out = append(out, v)
	}
	rev := strings.NewReplacer("ع", "3", "ح", "7", "ق", "9", "خ", "5", "ء", "2")
	if v := rev.Replace(q); v != q {
		out = append(out, v)
	}
	return out
}
