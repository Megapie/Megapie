// Package redact removes credentials from diagnostic text and archives.
package redact

import (
	"bytes"
	"encoding/json"
	"strings"
	"unsafe"

	"github.com/yetone/magpie/internal/jsonread"
	"github.com/yetone/magpie/internal/lazyre"
)

const Scrubbed = "[REDACTED]"

// secretName is a field's or header's name that says its value is a secret.
// A name that ends in pass (a db_pass) is one too (#2946); a name that only
// ends in key is not — a sort key, a cache key, a public key hold no secret.
var secretName = lazyre.New(`(?i)pass(word|wd|phrase)|secret|token|(?:api|access|priv(?:ate)?)[_-]?key|credential|authori[sz]ation|cookie|^key$|^pass$|_pass$`)

const (
	maskPass       = uint32(1)<<('p'-'a') | 1<<('a'-'a') | 1<<('s'-'a')
	maskSecret     = uint32(1)<<('s'-'a') | 1<<('e'-'a') | 1<<('c'-'a') | 1<<('r'-'a') | 1<<('t'-'a')
	maskToken      = uint32(1)<<('t'-'a') | 1<<('o'-'a') | 1<<('k'-'a') | 1<<('e'-'a') | 1<<('n'-'a')
	maskKey        = uint32(1)<<('k'-'a') | 1<<('e'-'a') | 1<<('y'-'a')
	maskCredential = uint32(1)<<('c'-'a') | 1<<('r'-'a') | 1<<('e'-'a') | 1<<('d'-'a') | 1<<('n'-'a') | 1<<('t'-'a') | 1<<('i'-'a') | 1<<('a'-'a') | 1<<('l'-'a')
	maskAuthori    = uint32(1)<<('a'-'a') | 1<<('u'-'a') | 1<<('t'-'a') | 1<<('h'-'a') | 1<<('o'-'a') | 1<<('r'-'a') | 1<<('i'-'a') | 1<<('n'-'a')
	maskCookie     = uint32(1)<<('c'-'a') | 1<<('o'-'a') | 1<<('k'-'a') | 1<<('i'-'a') | 1<<('e'-'a')
)

// SecretName says a field or header called name holds a secret: a token,
// key, password or cookie — not a count of tokens (max_tokens).
func SecretName(name string) bool {
	if len(name) < 3 {
		return false
	}
	var stack [128]byte
	var buf []byte
	if len(name) <= len(stack) {
		buf = stack[:len(name)]
	} else {
		buf = make([]byte, len(name))
	}
	var letters uint32
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 0x80 {
			n := strings.ToLower(name)
			return secretName.MatchString(n) && !strings.HasSuffix(n, "tokens") && !strings.HasSuffix(n, "token_count") && !cursorTokenField(name)
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c >= 'a' && c <= 'z' {
			letters |= 1 << (c - 'a')
		}
		buf[i] = c
	}
	// Quick reject via 26-bit letter mask before any substring check.
	if letters&maskKey != maskKey &&
		letters&maskPass != maskPass &&
		letters&maskToken != maskToken &&
		letters&maskSecret != maskSecret &&
		letters&maskCookie != maskCookie &&
		letters&maskAuthori != maskAuthori &&
		letters&maskCredential != maskCredential {
		return false
	}
	n := textView(buf)
	if strings.HasSuffix(n, "tokens") || strings.HasSuffix(n, "token_count") {
		return false
	}
	if letters&maskKey == maskKey {
		if n == "key" || hasPrefixedKey(n) {
			return true
		}
	}
	if letters&maskPass == maskPass {
		if n == "pass" || strings.HasSuffix(n, "_pass") ||
			strings.Contains(n, "password") || strings.Contains(n, "passwd") || strings.Contains(n, "passphrase") {
			return true
		}
	}
	if letters&maskToken == maskToken && strings.Contains(n, "token") && !cursorTokenField(name) {
		return true
	}
	if letters&maskSecret == maskSecret && strings.Contains(n, "secret") {
		return true
	}
	if letters&maskCookie == maskCookie && strings.Contains(n, "cookie") {
		return true
	}
	if letters&maskAuthori == maskAuthori && (strings.Contains(n, "authorization") || strings.Contains(n, "authorisation")) {
		return true
	}
	if letters&maskCredential == maskCredential && strings.Contains(n, "credential") {
		return true
	}
	return false
}

func hasPrefixedKey(n string) bool {
	for off := 0; off < len(n); {
		k := strings.Index(n[off:], "key")
		if k < 0 {
			return false
		}
		pos := off + k
		p := pos
		if p > 0 && (n[p-1] == '_' || n[p-1] == '-') {
			p--
		}
		pre := n[:p]
		if strings.HasSuffix(pre, "api") || strings.HasSuffix(pre, "access") || strings.HasSuffix(pre, "private") || strings.HasSuffix(pre, "priv") {
			return true
		}
		off = pos + 3
	}
	return false
}

// cursorTokenWords says words (from nameWords) name a non-credential
// pagination or continuation cursor token (continuationToken, nextPageToken,
// NextContinuationToken, page_token, cursor_token, syncToken, resumeToken,
// nextToken, prevPageToken) — never a credential token such as
// page_access_token, session_resume_token, auth_next_token, or csrf_token (#10912).
func cursorTokenWords(words []string) bool {
	if len(words) < 2 || words[len(words)-1] != "token" {
		return false
	}
	switch words[len(words)-2] {
	case "page", "pagination", "next", "prev", "previous", "cursor", "continuation", "sync", "resume":
	default:
		return false
	}
	for _, w := range words[:len(words)-1] {
		switch w {
		case "access", "refresh", "auth", "authentication", "authorization", "authorisation",
			"api", "apikey", "session", "bearer", "secret", "private", "priv",
			"oauth", "jwt", "csrf", "xsrf", "login", "signin", "signing",
			"verify", "verification", "reset", "recovery", "invite",
			"password", "passwd", "pass", "passphrase", "key", "cookie",
			"credential", "credentials", "id":
			return false
		}
		if strings.Contains(w, "secret") || strings.Contains(w, "pass") ||
			strings.Contains(w, "auth") || strings.Contains(w, "cookie") ||
			strings.Contains(w, "cred") || strings.Contains(w, "key") {
			return false
		}
	}
	return true
}

// cursorTokenField says a field name holds a pagination/continuation cursor
// rather than a credential token (#10912).
func cursorTokenField(name string) bool {
	return cursorTokenWords(nameWords(name))
}

// nameWords are a field's name's words in lower case: next_page_token,
// nextPageToken and X-Next-Page-Token are next, page, token.
func nameWords(name string) []string {
	var out []string
	w := []byte{}
	flush := func() {
		if len(w) > 0 {
			out = append(out, string(w))
			w = w[:0]
		}
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c == '_' || c == '-' || c == '.':
			flush()
		case c >= 'A' && c <= 'Z':
			if i > 0 && name[i-1] >= 'a' && name[i-1] <= 'z' {
				flush()
			}
			w = append(w, c+'a'-'A')
		default:
			w = append(w, c)
		}
	}
	flush()
	return out
}

var (
	apiKey = lazyre.Gated(`\b(?:sk-(?:ant-|proj-)?[A-Za-z0-9_-]{12,}|AIza[0-9A-Za-z_-]{20,}|gh[opsur]_[A-Za-z0-9]{20,}|AKIA[A-Z0-9]{16})`)
	token  = lazyre.Gated(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`)
	// OAuth's code is a parameter of a URL or a form; any other is an error's
	credential = lazyre.Gated(`(?i)(\b(?:bearer|basic)\s+|(?:(?:^|[?&"'\s])(?:api[_-]?key|key|access[_-]?token|refresh[_-]?token|id_token|token|auth|password|passwd|client[_-]?secret|sig|signature)|[?&]code)["']?\s*[:=]\s*["']?)[^"'\s&,}]+`)
)

// ReplaceAllString copies the entire text even on a miss. A word the
// pattern needs (such as "token") can occur often in ordinary replies.
func scrubMatches(pattern *lazyre.RE, s, replacement string) string {
	if !pattern.MatchString(s) {
		return s
	}
	return pattern.Regexp().ReplaceAllString(s, replacement)
}

func Scrub(s string) string {
	s = scrubMatches(apiKey, s, "[REDACTED:API_KEY]")
	s = scrubMatches(token, s, "[REDACTED:TOKEN]")
	return scrubMatches(credential, s, "$1"+Scrubbed)
}

// ScrubHeader is a header's value with its secrets taken out: all of it
// for a header named for one or a credential (Bearer, Basic), else what
// Scrub finds in it.
func ScrubHeader(name, value string) string {
	v := strings.ToLower(strings.TrimSpace(value))
	if SecretHeader(name) || strings.HasPrefix(v, "bearer ") || strings.HasPrefix(v, "basic ") {
		return Scrubbed
	}
	return Scrub(value)
}

// SecretHeader says a header called name carries a credential, by the
// words of its name: Authorization, Cookie and Set-Cookie, x-api-key and
// api-key, X-Goog-Api-Key, an X-Client-Key, any *-Token (Copilot's
// Copilot-Session-Token, X-Amz-Security-Token), *-Secret, *-Auth, a
// request's *-Signature. A count of tokens is no secret: Anthropic's
// anthropic-ratelimit-tokens-remaining and OpenAI's
// x-ratelimit-remaining-tokens are what a rate limit is debugged by. Nor
// is a key that names no credential: Idempotency-Key.
func SecretHeader(name string) bool {
	n := strings.ToLower(name)
	words := strings.FieldsFunc(n, func(r rune) bool { return r == '-' || r == '_' || r == '.' })
	kept := words[:0:0]
	for i, w := range words {
		switch w {
		case "authorization", "authorisation", "auth", "cookie", "token", "secret", "password", "passwd",
			"pass", "credential", "credentials", "signature", "apikey", "csrf", "xsrf":
			return true
		case "key":
			if i == 0 || !headerKeyNotSecret[words[i-1]] {
				return true
			}
		case "tokens":
			continue // a count of them
		}
		for _, end := range []string{"token", "secret", "cookie", "apikey", "password"} {
			if strings.HasSuffix(w, end) {
				return true // accesstoken, clientsecret, setcookie
			}
		}
		kept = append(kept, w)
	}
	// what a field's name says (x-access-key, x-private-key-id), its count
	// of tokens left out
	return SecretName(strings.Join(kept, "-"))
}

// headerKeyNotSecret are the words before "key" in a header that names no
// credential.
var headerKeyNotSecret = map[string]bool{"idempotency": true, "cache": true, "public": true, "sort": true, "partition": true}

// ScrubJSON is a body with its secrets taken out: a JSON one string by
// string, a field named for a secret wholly; a stream's events each as
// JSON, line by line; anything else as text. A picture's data is left as
// it is.
func ScrubJSON(body []byte) []byte {
	if out, ok := scrubJSON(body); ok {
		return out
	}
	var out []byte
	start := 0
	for line := range bytes.SplitAfterSeq(body, []byte("\n")) {
		clean := scrubLine(line)
		if out == nil && clean != textView(line) {
			out = make([]byte, 0, len(body))
			out = append(out, body[:start]...)
		}
		if out != nil {
			out = append(out, clean...)
		}
		start += len(line)
	}
	if out == nil {
		return body
	}
	return out
}

// An SSE field is written as "data: " followed by its JSON and the
// original line ending. The caller only copies a line if the body changes.
func scrubLine(line []byte) string {
	if rest, ok := bytes.CutPrefix(line, []byte("data:")); ok {
		if payload, valid := scrubJSON(bytes.TrimSpace(rest)); valid {
			end := len(bytes.TrimRight(rest, "\r\n"))
			if end > 0 && rest[0] == ' ' && bytes.Equal(rest[1:end], payload) {
				return textView(line)
			}
			return "data: " + string(payload) + string(rest[end:])
		}
	}
	return Scrub(textView(line))
}

// Only for the duration of a read, while b is left untouched.
func textView(b []byte) string { return unsafe.String(unsafe.SliceData(b), len(b)) }

func scrubJSON(b []byte) ([]byte, bool) {
	if !json.Valid(b) {
		return nil, false
	}
	var out bytes.Buffer
	var key string
	last := 0
	r := jsonread.Reader{B: b}
	for r.I < len(b) {
		offset := bytes.IndexByte(b[r.I:], '"')
		if offset < 0 {
			break
		}
		r.I += offset
		at := r.I
		if !r.Skip() {
			return nil, false
		}
		end := r.I
		raw := b[at+1 : end-1]
		s := textView(raw)
		if bytes.IndexByte(raw, '\\') >= 0 {
			s = jsonread.Text(raw)
		}
		r.Space()
		if r.Peek() == ':' {
			r.I++
			r.Space()
			if r.Peek() == '"' {
				key = s
			}
			continue
		}
		v := s
		if key != "" && SecretName(key) {
			v = Scrubbed
		} else if !strings.HasPrefix(s, "data:") {
			v = Scrub(s)
		}
		key = ""
		if s != v {
			out.Write(b[last:at])
			q, _ := json.Marshal(v)
			out.Write(q)
			last = end
		}
	}
	if last == 0 {
		return b, true
	}
	out.Write(b[last:])
	return out.Bytes(), true
}
