package cdb

import "strings"

const (
	CueHotA   = "hot_a"
	CueHotB   = "hot_b"
	CueHotC   = "hot_c"
	CueHotD   = "hot_d"
	CueHotE   = "hot_e"
	CueHotF   = "hot_f"
	CueHotG   = "hot_g"
	CueHotH   = "hot_h"
	CueMemory = "memory"
)

// ! unsorted: index is rekordbox's cue kind; 4 is unused
var rekordboxCueKinds = []string{CueMemory, CueHotA, CueHotB, CueHotC, "", CueHotD, CueHotE, CueHotF, CueHotG, CueHotH}

// ! unsorted: index is rekordbox's key code, 0-11 major and 12-23 minor, from A
var rekordboxKeys = []string{
	"11B", "6B", "1B", "8B", "3B", "10B", "5B", "12B", "7B", "2B", "9B", "4B",
	"8A", "3A", "10A", "5A", "12A", "7A", "2A", "9A", "4A", "11A", "6A", "1A",
}

// ! unsorted: index is the semitone above A, spelled as rekordbox shows it
var roots = []string{"A", "Bb", "B", "C", "Db", "D", "Eb", "E", "F", "F#", "G", "Ab"}

var aliases = map[string]string{"A#": "Bb", "C#": "Db", "D#": "Eb", "G#": "Ab", "Gb": "F#"}

func CueKindFromRekordbox(kind int64) (string, bool) {
	if kind < 0 || kind >= int64(len(rekordboxCueKinds)) || rekordboxCueKinds[kind] == "" {
		return "", false
	}
	return rekordboxCueKinds[kind], true
}

func RekordboxCueKind(kind string) (int64, bool) {
	for i, k := range rekordboxCueKinds {
		if k != "" && k == kind {
			return int64(i), true
		}
	}
	return 0, false
}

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

func KeyFromName(name string) (string, bool) {
	name = strings.TrimSpace(name)
	minor := strings.HasSuffix(name, "m")
	root := strings.TrimSuffix(name, "m")
	if a, ok := aliases[root]; ok {
		root = a
	}
	for i, r := range roots {
		if r == root {
			if minor {
				i += 12
			}
			return KeyFromRekordboxCode(i)
		}
	}
	return "", false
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
