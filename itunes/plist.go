package itunes

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/cockroachdb/errors"
)

type dict map[string]any

func (d dict) str(k string) string {
	s, _ := d[k].(string)
	return s
}

func (d dict) int(k string) int64 {
	switch v := d[k].(type) {
	case int64:
		return v
	case float64:
		return int64(v)
	}
	return 0
}

func (d dict) bool(k string) bool {
	b, _ := d[k].(bool)
	return b
}

func (d dict) date(k string) time.Time {
	t, _ := d[k].(time.Time)
	return t
}

func (d dict) dict(k string) dict {
	v, _ := d[k].(dict)
	return v
}

func (d dict) array(k string) []any {
	v, _ := d[k].([]any)
	return v
}

const (
	maxDepth  = 256
	maxRefLen = 32
)

type missing struct{}

type plistDecoder struct {
	coerced int
	ctx     context.Context
	depth   int
	xml     *xml.Decoder
}

// ! decodePlist reads values it can't parse, such as an empty integer or a date without a zone, as
// ! absent, and characters XML can't hold, written out or as references, as U+FFFD. It reports how
// ! many it changed.
func decodePlist(ctx context.Context, r io.Reader) (any, int, error) {
	clean := &cleanReader{in: bufio.NewReader(r)}
	p := &plistDecoder{ctx: ctx, xml: xml.NewDecoder(clean)}
	v, err := p.root()
	return v, p.coerced + clean.replaced, err
}

func (p *plistDecoder) root() (any, error) {
	start, err := p.start()
	if err != nil {
		return nil, err
	}
	if start.Name.Local != "plist" {
		return nil, errors.Newf("itunes: plist: unexpected <%s>", start.Name.Local)
	}
	start, err = p.start()
	if err != nil {
		return nil, err
	}
	v, err := p.value(start)
	if _, ok := v.(missing); ok {
		return nil, err
	}
	return v, err
}

type cleanReader struct {
	in       *bufio.Reader
	pending  []byte
	replaced int
}

func (c *cleanReader) Read(b []byte) (int, error) {
	n := copy(b, c.pending)
	c.pending = c.pending[n:]
	var buf [utf8.UTFMax]byte
	for n < len(b) {
		r, size, err := c.in.ReadRune()
		if err != nil {
			if n > 0 {
				return n, nil
			}
			return 0, err
		}
		if r == utf8.RuneError && size == 1 || !xmlChar(r) || r == '&' && c.skipBadRef() {
			r = utf8.RuneError
			c.replaced++
		}
		w := utf8.EncodeRune(buf[:], r)
		m := copy(b[n:], buf[:w])
		c.pending = append(c.pending, buf[m:w]...)
		n += m
	}
	return n, nil
}

// ! skipBadRef drops a character reference to a character XML can't hold, such as &#11;, which would
// ! fail the whole document. It reads after the & that was just read.
func (c *cleanReader) skipBadRef() bool {
	ref, _ := c.in.Peek(maxRefLen)
	end := bytes.IndexByte(ref, ';')
	if end < 2 || ref[0] != '#' {
		return false
	}
	digits, base := ref[1:end], 10
	if digits[0] == 'x' {
		digits, base = digits[1:], 16
	}
	n, err := strconv.ParseUint(string(digits), base, 64)
	if errors.Is(err, strconv.ErrSyntax) || err == nil && n <= unicode.MaxRune && xmlChar(rune(n)) {
		return false
	}
	_, err = c.in.Discard(end + 1)
	return err == nil
}

func xmlChar(r rune) bool {
	return r == '\t' || r == '\n' || r == '\r' || r >= 0x20 && r <= 0xD7FF || r >= 0xE000 && r <= 0xFFFD || r >= 0x10000 && r <= 0x10FFFF
}

func (p *plistDecoder) token() (xml.Token, error) {
	tok, err := p.xml.Token()
	if errors.Is(err, io.EOF) {
		return nil, errors.New("itunes: plist: unexpected end of file")
	}
	return tok, errors.Wrap(err, "itunes: plist")
}

func (p *plistDecoder) start() (xml.StartElement, error) {
	for {
		tok, err := p.token()
		if err != nil {
			return xml.StartElement{}, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			return t, nil
		case xml.EndElement:
			return xml.StartElement{}, errors.Newf("itunes: plist: unexpected </%s>", t.Name.Local)
		}
	}
}

func (p *plistDecoder) next() (xml.StartElement, bool, error) {
	for {
		tok, err := p.token()
		if err != nil {
			return xml.StartElement{}, false, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			return t, true, nil
		case xml.EndElement:
			return xml.StartElement{}, false, nil
		}
	}
}

func (p *plistDecoder) text() (string, error) {
	var b strings.Builder
	for {
		tok, err := p.token()
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.CharData:
			b.Write(t)
		case xml.StartElement:
			return "", errors.Newf("itunes: plist: unexpected <%s> in text", t.Name.Local)
		case xml.EndElement:
			return b.String(), nil
		}
	}
}

func (p *plistDecoder) value(start xml.StartElement) (any, error) {
	switch start.Name.Local {
	case "dict", "array":
		if p.depth++; p.depth > maxDepth {
			return nil, errors.Newf("itunes: plist: nested deeper than %d levels", maxDepth)
		}
		defer func() { p.depth-- }()
		if start.Name.Local == "dict" {
			return p.dict()
		}
		return p.array()
	case "true", "false":
		_, err := p.text()
		return start.Name.Local == "true", err
	}
	s, err := p.text()
	if err != nil {
		return nil, err
	}
	var v any
	switch start.Name.Local {
	case "string":
		return s, nil
	case "integer":
		v, err = strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	case "real":
		v, err = strconv.ParseFloat(strings.TrimSpace(s), 64)
	case "date":
		v, err = time.Parse(time.RFC3339, strings.TrimSpace(s))
	case "data":
		v, err = base64.StdEncoding.DecodeString(strings.Join(strings.Fields(s), ""))
	default:
		return nil, errors.Newf("itunes: plist: unknown element <%s>", start.Name.Local)
	}
	if err != nil {
		p.coerced++
		return missing{}, nil
	}
	return v, nil
}

func (p *plistDecoder) dict() (dict, error) {
	if err := p.ctx.Err(); err != nil {
		return nil, err
	}
	d := dict{}
	for {
		start, ok, err := p.next()
		if err != nil || !ok {
			return d, err
		}
		if start.Name.Local != "key" {
			return nil, errors.Newf("itunes: plist: <%s> where a key belongs", start.Name.Local)
		}
		k, err := p.text()
		if err != nil {
			return nil, err
		}
		start, err = p.start()
		if err != nil {
			return nil, err
		}
		v, err := p.value(start)
		if err != nil {
			return nil, err
		}
		if _, ok := v.(missing); !ok {
			d[k] = v
		}
	}
}

func (p *plistDecoder) array() ([]any, error) {
	var a []any
	for {
		start, ok, err := p.next()
		if err != nil || !ok {
			return a, err
		}
		v, err := p.value(start)
		if err != nil {
			return nil, err
		}
		if _, ok := v.(missing); !ok {
			a = append(a, v)
		}
	}
}
