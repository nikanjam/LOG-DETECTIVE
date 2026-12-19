package redaction

import "regexp"

// Redactor masks common secret patterns before persistence.
// Generic pattern matching cannot guarantee that every secret is removed.
type Redactor struct {
	rules []rule
}

type rule struct {
	re   *regexp.Regexp
	repl string
}

func New() *Redactor {
	return &Redactor{rules: []rule{
		{regexp.MustCompile(`(?i)(authorization\s*:\s*bearer\s+)[^\s]+`), `${1}[REDACTED]`},
		{regexp.MustCompile(`(?i)(authorization\s*:\s*basic\s+)[^\s]+`), `${1}[REDACTED]`},
		{regexp.MustCompile(`(?i)((?:password|passwd|pwd)\s*[=:]\s*)([^\s&;]+)`), `${1}[REDACTED]`},
		{regexp.MustCompile(`(?i)((?:api[_-]?key|access[_-]?token|auth[_-]?token|secret)\s*[=:]\s*)([^\s&;]+)`), `${1}[REDACTED]`},
		{regexp.MustCompile(`(?i)((?:session(?:id|_id)?|sid)\s*[=:]\s*)([^\s&;]+)`), `${1}[REDACTED]`},
		{regexp.MustCompile(`(?i)(cookie\s*:\s*).+`), `${1}[REDACTED]`},
		{regexp.MustCompile(`(?i)([a-z0-9._%+\-]+://[^:\s/]+):([^@\s/]+)@`), `${1}:[REDACTED]@`},
		{regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`), `[REDACTED PRIVATE KEY]`},
	}}
}

func (r *Redactor) Apply(message string) (string, bool) {
	out := message
	changed := false
	for _, rule := range r.rules {
		next := rule.re.ReplaceAllString(out, rule.repl)
		if next != out {
			changed = true
			out = next
		}
	}
	return out, changed
}
