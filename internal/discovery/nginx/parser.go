package nginx

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

type LogRef struct {
	Kind         string
	Path         string
	ConfigSource string
	Unsupported  string
}

type Parser struct {
	seen map[string]bool
}

func ParseFile(path string) ([]LogRef, error) {
	p := &Parser{seen: map[string]bool{}}
	return p.parseFile(path, filepath.Dir(path))
}

func (p *Parser) parseFile(path, prefix string) ([]LogRef, error) {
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
	return p.walk(tokens, abs, prefix)
}

func (p *Parser) walk(tokens []string, configPath, prefix string) ([]LogRef, error) {
	var refs []LogRef
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		switch tok {
		case "include":
			if i+1 >= len(tokens) {
				return nil, fmt.Errorf("%s: include missing argument", configPath)
			}
			pattern := tokens[i+1]
			i++
			if !filepath.IsAbs(pattern) {
				pattern = filepath.Join(prefix, pattern)
			}
			matches, err := filepath.Glob(pattern)
			if err != nil {
				return nil, err
			}
			for _, match := range matches {
				more, err := p.parseFile(match, prefix)
				if err != nil {
					if os.IsPermission(err) {
						refs = append(refs, LogRef{Kind: "include", ConfigSource: match, Unsupported: "permission_denied"})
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
			ref := LogRef{Kind: tok, ConfigSource: configPath}
			switch {
			case target == "off":
				continue
			case strings.HasPrefix(target, "syslog:"):
				ref.Unsupported = "syslog"
				refs = append(refs, ref)
			case strings.Contains(target, "$"):
				ref.Unsupported = "variable_path"
				ref.Path = target
				refs = append(refs, ref)
			default:
				if !filepath.IsAbs(target) {
					target = filepath.Join(prefix, target)
				}
				ref.Path = filepath.Clean(target)
				refs = append(refs, ref)
			}
		}
	}
	return refs, nil
}

func tokenize(src string) ([]string, error) {
	var tokens []string
	var b strings.Builder
	inQuote := rune(0)
	escaped := false
	flush := func() {
		if b.Len() > 0 {
			tokens = append(tokens, b.String())
			b.Reset()
		}
	}
	for _, r := range src {
		if escaped {
			b.WriteRune(r)
			escaped = false
			continue
		}
		if r == '\\' {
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
			// skip comment by consuming until newline handled below via state
			inQuote = '#'
		case '\'', '"':
			flush()
			inQuote = r
		case '{', '}', ';':
			flush()
			tokens = append(tokens, string(r))
		default:
			if inQuote == '#' {
				if r == '\n' {
					inQuote = 0
				}
				continue
			}
			if unicode.IsSpace(r) {
				flush()
				continue
			}
			b.WriteRune(r)
		}
	}
	if inQuote != 0 && inQuote != '#' {
		return nil, fmt.Errorf("unterminated quote")
	}
	flush()
	return tokens, nil
}
