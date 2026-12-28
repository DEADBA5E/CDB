// ! Package trmdtest makes Traktor data and audio files that carry it, for tests. Traktor ignores the data it
// ! makes, whose checksum is 0.
package trmdtest

import (
	"bytes"
	"encoding/binary"
	"math"
	"time"
	"unicode/utf16"

	"github.com/DEADBA5E/CDB/traktor/trmd"
)

// ! A Chunk is a node of Traktor's chunk tree. A chunk with Children has no Data of its own.
type Chunk struct {
	Children []Chunk
	Data     []byte
	ID       string
}

func (c Chunk) Bytes() []byte {
	data := c.Data
	if len(c.Children) > 0 {
		data = nil
		for _, k := range c.Children {
			data = append(data, k.Bytes()...)
		}
	}
	id := []byte(c.ID)
	out := []byte{id[3], id[2], id[1], id[0]}
	out = binary.LittleEndian.AppendUint32(out, uint32(len(data)))
	out = binary.LittleEndian.AppendUint32(out, uint32(len(c.Children)))
	return append(out, data...)
}

// ! Tree is the root chunk of a, as Traktor lays it out.
func Tree(a trmd.Analysis) Chunk {
	header := Chunk{Children: []Chunk{
		{Data: Int(0), ID: "CHKS"},
		{Data: Date(a.Modified), ID: "FMOD"},
		{Data: Int(a.Version), ID: "VRSN"},
	}, ID: " HDR"}
	data := []Chunk{
		{Data: Float(a.Analyzed), ID: "ANDB"},
		{Data: Float(a.BPMQuality), ID: "BPMQ"},
		{Data: Cues(a.Cues), ID: "CUEP"},
		{Data: Float(a.BPM), ID: "HBPM"},
		{Data: Float(a.Perceived), ID: "PCDB"},
		{Data: Float(a.Peak), ID: "PKDB"},
		{Data: Text("Title"), ID: "TIT2"},
		{Data: Int(a.Playtime), ID: "TLEN"},
	}
	if a.Key != nil {
		data = append(data, Chunk{Data: Int(*a.Key), ID: "MKEY"})
	}
	return Chunk{Children: []Chunk{header, {Children: data, ID: "DATA"}}, ID: "TRMD"}
}

// ! Encode is the data of the PRIV frame for a, followed by padding as Traktor writes it.
func Encode(a trmd.Analysis) []byte {
	return append(Tree(a).Bytes(), make([]byte, 512)...)
}

func Int(n int64) []byte {
	return binary.LittleEndian.AppendUint32(nil, uint32(int32(n)))
}

func Float(f float64) []byte {
	return binary.LittleEndian.AppendUint32(nil, math.Float32bits(float32(f)))
}

func Date(t time.Time) []byte {
	if t.IsZero() {
		return make([]byte, 4)
	}
	return binary.LittleEndian.AppendUint16([]byte{byte(t.Day()), byte(t.Month())}, uint16(t.Year()))
}

func Text(s string) []byte {
	units := utf16.Encode([]rune(s))
	out := binary.LittleEndian.AppendUint32(nil, uint32(len(units)))
	for _, u := range units {
		out = binary.LittleEndian.AppendUint16(out, u)
	}
	return out
}

func Cues(cues []trmd.Cue) []byte {
	le := binary.LittleEndian
	out := le.AppendUint32(nil, uint32(len(cues)))
	for _, c := range cues {
		out = le.AppendUint32(out, 1)
		out = append(out, Text(c.Name)...)
		out = le.AppendUint32(out, uint32(int32(c.DisplayOrder)))
		out = le.AppendUint32(out, uint32(int32(c.Type)))
		out = le.AppendUint64(out, math.Float64bits(c.Start))
		out = le.AppendUint64(out, math.Float64bits(c.Len))
		out = le.AppendUint32(out, uint32(int32(c.Repeats)))
		out = le.AppendUint32(out, uint32(int32(c.HotCue)))
	}
	return out
}

// ! MP3 is the start of an MP3 file: an ID3v2.4 tag with a title and the PRIV frame of data, then a little
// ! audio.
func MP3(data []byte) []byte {
	var frames bytes.Buffer
	frame(&frames, "TIT2", append([]byte{3}, "Title"...))
	frame(&frames, "PRIV", append([]byte("TRAKTOR4\x00"), data...))
	tag := append([]byte{'I', 'D', '3', 4, 0, 0}, syncsafe(frames.Len())...)
	return append(append(tag, frames.Bytes()...), 0xFF, 0xFB, 0x90, 0x00)
}

func frame(b *bytes.Buffer, id string, body []byte) {
	b.WriteString(id)
	b.Write(syncsafe(len(body)))
	b.Write([]byte{0, 0})
	b.Write(body)
}

func syncsafe(n int) []byte {
	return []byte{byte(n >> 21 & 0x7F), byte(n >> 14 & 0x7F), byte(n >> 7 & 0x7F), byte(n & 0x7F)}
}
