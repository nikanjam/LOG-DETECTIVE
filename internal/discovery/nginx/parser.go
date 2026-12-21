package nginx

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// LogRef is one discovered log destination.
// This parser understands a documented subset of nginx.conf. It is not a full
// Nginx configuration engine.
type LogRef struct {
	Kind         string
	Path         string
	ConfigSource string
	Unsupported  string
}

type Parser struct {
	seen   map[string]bool
	prefix string
	stack  []string
}

type logDirective struct {
	kind        string
	path        string
	unsupported string
	off         bool
}

func ParseFile(path string) ([]LogRef, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	p := &Parser{seen: map[string]bool{}, prefix: filepath.Dir(abs)}
	return p.parseFile(abs)
}

func ParseBytes(src, configPath, prefix string) ([]LogRef, error) {
	p := &Parser{seen: map[string]bool{}, prefix: prefix}
	tokens, err := tokenize(src)
	if err != nil {
		return nil, err
	}
	return p.walk(tokens, configPath)
}

func (p *Parser) parseFile(path string) ([]LogRef, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if p.seen[abs] {
		return nil, nil
	}
	p.seen[abs] = true
	raw, err := os.ReadFile(abs)
	if err != nil {
		return nil, err
	}
	tokens, err := tokenize(string(raw))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", abs, err)
	}
	return p.walk(tokens, abs)
}

func (p *Parser) walk(tokens []string, configPath string) ([]LogRef, error) {
	var refs []LogRef
	// Nginx defaults when no directive is present in the effective context.
	access := []logDirective{{kind: "access_log", path: "logs/access.log"}}
	errors := []logDirective{{kind: "error_log", path: "logs/error.log"}}
	type frame struct {
		access []logDirective
		errors []logDirective
		setA   bool
		setE   bool
	}
	frames := []frame{{access: access, errors: errors}}

	emit := func() {
		top := frames[len(frames)-1]
		for _, dir := range append(append([]logDirective{}, top.access...), top.errors...) {
			ref := LogRef{Kind: dir.kind, ConfigSource: configPath, Path: dir.path, Unsupported: dir.unsupported}
			if dir.off {
				continue
			}
			refs = append(refs, ref)
		}
	}

	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		switch tok {
		case "{":
			frames = append(frames, frames[len(frames)-1])
		case "}":
			if len(frames) > 1 {
				emit()
				frames = frames[:len(frames)-1]
			}
		case "include":
			if i+1 >= len(tokens) {
				return nil, fmt.Errorf("%s: include missing argument", configPath)
			}
			pattern := tokens[i+1]
			i++
			if i+1 < len(tokens) && tokens[i+1] == ";" {
				i++
			}
			if !filepath.IsAbs(pattern) {
				pattern = filepath.Join(p.prefix, pattern)
			}
			matches, err := filepath.Glob(pattern)
			if err != nil {
				return nil, err
			}
			if len(matches) == 0 {
				refs = append(refs, LogRef{Kind: "include", ConfigSource: pattern, Unsupported: "missing_include"})
				continue
			}
			for _, match := range matches {
				more, err := p.parseFile(match)
				if err != nil {
					if os.IsPermission(err) {
						refs = append(refs, LogRef{Kind: "include", ConfigSource: match, Unsupported: "permission_denied"})
						continue
					}
					if os.IsNotExist(err) {
						refs = append(refs, LogRef{Kind: "include", ConfigSource: match, Unsupported: "missing_include"})
						continue
					}
					return nil, err
				}
				refs = append(refs, more...)
			}
		case "access_log", "error_log":
			if i+1 >= len(tokens) {
				return nil, fmt.Errorf("%s: %s missing argument", configPath, tok)
			}
			target := tokens[i+1]
			i++
			for i+1 < len(tokens) && tokens[i+1] != ";" && tokens[i+1] != "{" && tokens[i+1] != "}" {
				i++
			}
			if i+1 < len(tokens) && tokens[i+1] == ";" {
				i++
			}
			dir := classifyLog(tok, target, p.prefix)
			top := &frames[len(frames)-1]
			if tok == "access_log" {
				if !top.setA {
					top.access = nil
					top.setA = true
				}
				if dir.off {
					top.access = nil
				} else {
					top.access = append(top.access, dir)
				}
			} else {
				if !top.setE {
					top.errors = nil
					top.setE = true
				}
				top.errors = append(top.errors, dir)
			}
		}
	}
	emit()
	return dedupe(refs), nil
}

func classifyLog(kind, target, prefix string) logDirective {
	dir := logDirective{kind: kind, path: target}
	switch {
	case target == "off":
		dir.off = true
	case target == "stderr" || target == "memory:" || strings.HasPrefix(target, "memory:"):
		dir.unsupported = "non_file"
		dir.path = target
	case strings.HasPrefix(target, "syslog:"):
		dir.unsupported = "syslog"
	case strings.Contains(target, "$"):
		dir.unsupported = "variable_path"
	default:
		if !filepath.IsAbs(target) {
			target = filepath.Join(prefix, target)
		}
		dir.path = filepath.Clean(target)
	}
	return dir
}

func dedupe(refs []LogRef) []LogRef {
	seen := map[string]bool{}
	var out []LogRef
	for _, ref := range refs {
		key := ref.Kind + "\n" + ref.Path + "\n" + ref.Unsupported + "\n" + ref.ConfigSource
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, ref)
	}
	return out
}

func tokenize(src string) ([]string, error) {
	var tokens []string
	var b strings.Builder
	inQuote := rune(0)
	escaped := false
	comment := false
	flush := func() {
		if b.Len() > 0 {
			tokens = append(tokens, b.String())
			b.Reset()
		}
	}
	for _, r := range src {
		if comment {
			if r == '\n' {
				comment = false
			}
			continue
		}
		if escaped {
			b.WriteRune(r)
			escaped = false
			continue
		}
		if r == '\\' && inQuote != '\'' {
			escaped = true
			continue
		}
		if inQuote != 0 {
			if r == inQuote {
				inQuote = 0
				flush()
				continue
			}
			b.WriteRune(r)
			continue
		}
		switch r {
		case '#':
			flush()
			comment = true
		case '\'', '"':
			flush()
			inQuote = r
		case '{', '}', ';':
			flush()
			tokens = append(tokens, string(r))
		default:
			if unicode.IsSpace(r) {
				flush()
				continue
			}
			b.WriteRune(r)
		}
	}
	if inQuote != 0 {
		return nil, fmt.Errorf("unterminated quote")
	}
	flush()
	return tokens, nil
}
