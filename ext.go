package cdb

import (
	"bytes"
	"encoding/json"

	"github.com/cockroachdb/errors"
)

func ExtGet(ext *string, ns string, v any) (bool, error) {
	if ext == nil {
		return false, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(*ext), &m); err != nil {
		return false, errors.Wrap(err, "cdb: ext")
	}
	raw, ok := m[ns]
	if !ok {
		return false, nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	return true, errors.Wrapf(d.Decode(v), "cdb: ext %s", ns)
}

func ExtSet(ext *string, ns string, v any) (*string, error) {
	m := map[string]json.RawMessage{}
	if ext != nil {
		if err := json.Unmarshal([]byte(*ext), &m); err != nil {
			return nil, errors.Wrap(err, "cdb: ext")
		}
	}
	if v == nil {
		delete(m, ns)
	} else {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, errors.Wrapf(err, "cdb: ext %s", ns)
		}
		m[ns] = raw
	}
	if len(m) == 0 {
		return nil, nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, errors.Wrap(err, "cdb: ext")
	}
	s := string(b)
	return &s, nil
}
