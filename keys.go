package cdb

import "strings"

// ! unsorted: index is rekordbox's key code, 0-11 major and 12-23 minor, from A
var rekordboxKeys = []string{
	"11B", "6B", "1B", "8B", "3B", "10B", "5B", "12B", "7B", "2B", "9B", "4B",
	"8A", "3A", "10A", "5A", "12A", "7A", "2A", "9A", "4A", "11A", "6A", "1A",
}

// ! unsorted: index is the semitone above A, spelled as rekordbox shows it
var roots = []string{"A", "Bb", "B", "C", "Db", "D", "Eb", "E", "F", "F#", "G", "Ab"}

// ! letters are the semitones of the natural notes above A.
var letters = map[byte]int{'a': 0, 'b': 2, 'c': 3, 'd': 5, 'e': 7, 'f': 8, 'g': 10}

func KeyFromRekordboxCode(code int) (string, bool) {
	if code < 0 || code >= len(rekordboxKeys) {
		return "", false
	}
	return rekordboxKeys[code], true
}

func RekordboxKeyCode(camelot string) (int, bool) {
	for i, k := range rekordboxKeys {
		if strings.EqualFold(k, camelot) {
			return i, true
		}
	}
	return 0, false
}

// ! KeyFromName reads a key in Camelot, such as 8A, or by name: a note, a sharp or flat, and m, min
// ! or minor for minor, or M, maj, major or nothing for major, such as Am, G#min, Dbmaj or C. A note
// ! with no suffix must be a capital, so a stray tag such as d or ab is not read as a key; min, maj,
// ! minor and major can be in any case.
func KeyFromName(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if code, ok := RekordboxKeyCode(name); ok {
		return rekordboxKeys[code], true
	}
	s := strings.NewReplacer("\u266f", "#", "\u266d", "b").Replace(strings.Join(strings.Fields(name), ""))
	if s == "" {
		return "", false
	}
	semitone, ok := letters[s[0]|0x20]
	if !ok {
		return "", false
	}
	capital := s[0] < 'a'
	switch s = s[1:]; {
	case strings.HasPrefix(s, "#"):
		semitone, s = semitone+1, s[1:]
	case strings.HasPrefix(s, "b"):
		semitone, s = semitone-1, s[1:]
	}
	code := (semitone + 12) % 12
	switch {
	case s == "" && capital, s == "M", strings.EqualFold(s, "maj"), strings.EqualFold(s, "major"):
	case s == "m", strings.EqualFold(s, "min"), strings.EqualFold(s, "minor"):
		code += 12
	default:
		return "", false
	}
	return KeyFromRekordboxCode(code)
}

func KeyName(camelot string) (string, bool) {
	code, ok := RekordboxKeyCode(camelot)
	if !ok {
		return "", false
	}
	if code >= 12 {
		return roots[code-12] + "m", true
	}
	return roots[code], true
}
