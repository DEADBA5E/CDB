package itunes

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPlist(t *testing.T) {
	t.Run("values", func(t *testing.T) {
		doc := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple Computer//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>string</key><string>Rock &amp; Roll</string>
	<key>empty</key><string/>
	<key>integer</key><integer> -42 </integer>
	<key>real</key><real>128.5</real>
	<key>true</key><true/>
	<key>false</key><false/>
	<key>date</key><date>2016-05-02T22:25:44Z</date>
	<key>data</key>
	<data>
	aGVs
	bG8=
	</data>
	<key>array</key>
	<array>
		<integer>1</integer>
		<dict>
			<key>nested</key><string>yes</string>
		</dict>
		<array/>
	</array>
	<key>dict</key><dict/>
</dict>
</plist>`
		v, coerced, err := decodePlist(t.Context(), strings.NewReader(doc))
		require.NoError(t, err)
		require.Zero(t, coerced)
		require.Equal(t, dict{
			"array":   []any{int64(1), dict{"nested": "yes"}, []any(nil)},
			"data":    []byte("hello"),
			"date":    time.Date(2016, 5, 2, 22, 25, 44, 0, time.UTC),
			"dict":    dict{},
			"empty":   "",
			"false":   false,
			"integer": int64(-42),
			"real":    128.5,
			"string":  "Rock & Roll",
			"true":    true,
		}, v)
	})
	t.Run("errors", func(t *testing.T) {
		for _, tc := range []struct {
			doc  string
			name string
		}{
			{doc: `<dict/>`, name: "not a plist"},
			{doc: "<plist>" + strings.Repeat("<array>", 300) + "</plist>", name: "nested too deep"},
			{doc: `<plist><set/></plist>`, name: "unknown element"},
			{doc: `<plist><dict><string>a</string></dict></plist>`, name: "value as key"},
			{doc: `<plist><dict><key>a</key></dict></plist>`, name: "missing value"},
			{doc: `<plist><dict><key>a</key><string>b</string>`, name: "truncated"},
			{doc: `<plist><string>a<b/></string></plist>`, name: "element in text"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, _, err := decodePlist(t.Context(), strings.NewReader(tc.doc))
				require.Error(t, err)
			})
		}
	})
	t.Run("coerced", func(t *testing.T) {
		for _, tc := range []struct {
			doc  string
			name string
			want dict
		}{
			{doc: `<integer></integer>`, name: "empty integer", want: dict{}},
			{doc: `<integer>99999999999999999999</integer>`, name: "integer out of range", want: dict{}},
			{doc: `<real>fast</real>`, name: "bad real", want: dict{}},
			{doc: `<date>2016-05-02T22:25:44</date>`, name: "date without zone", want: dict{}},
			{doc: `<data>!!</data>`, name: "bad data", want: dict{}},
			{doc: "<string>a\x01b</string>", name: "control character", want: dict{"v": "a\uFFFDb"}},
			{doc: "<string>a\xffb</string>", name: "invalid utf-8", want: dict{"v": "a\uFFFDb"}},
			{doc: "<string>a&#11;b</string>", name: "reference to a control character", want: dict{"v": "a\uFFFDb"}},
			{doc: "<string>a&#x0000b;b</string>", name: "hexadecimal reference to a control character", want: dict{"v": "a\uFFFDb"}},
			{doc: "<string>a&#99999999999;b&amp;#11;&#65;</string>", name: "reference out of range", want: dict{"v": "a\uFFFDb&#11;A"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				v, coerced, err := decodePlist(t.Context(), strings.NewReader("<plist><dict><key>v</key>"+tc.doc+"</dict></plist>"))
				require.NoError(t, err)
				require.Equal(t, tc.want, v)
				require.Equal(t, 1, coerced)
			})
		}
	})
}
