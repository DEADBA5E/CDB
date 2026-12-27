// ! Package xmlclean reads XML that holds characters XML can't, as written by DJ software.
package xmlclean

import (
	"bufio"
	"bytes"
	"io"
	"strconv"
	"unicode"
	"unicode/utf8"

	"github.com/cockroachdb/errors"
)

const maxRefLen = 32

// ! A Reader passes XML through with each character XML can't hold, written out or as a character
// ! reference, and each byte that isn't UTF-8, replaced by U+FFFD.
type Reader struct {
	in       *bufio.Reader
	pending  []byte
	replaced int
}

func NewReader(r io.Reader) *Reader {
	return &Reader{in: bufio.NewReader(r)}
}

func (c *Reader) Read(b []byte) (int, error) {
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
func (c *Reader) skipBadRef() bool {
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

// ! Replaced counts the characters replaced so far.
func (c *Reader) Replaced() int {
	return c.replaced
}
