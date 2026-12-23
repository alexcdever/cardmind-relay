package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

var (
	errInvalidJSON  = errors.New("invalid json object")
	errTrailingJSON = errors.New("trailing json data")
)

// decodeObject decodes exactly one JSON object, rejecting duplicate keys and
// trailing data. Values stay raw so callers can enforce their own field set.
func decodeObject(data []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	token, err := dec.Token()
	if err != nil {
		return nil, errInvalidJSON
	}
	if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return nil, errInvalidJSON
	}
	out := make(map[string]json.RawMessage)
	for dec.More() {
		keyToken, err := dec.Token()
		if err != nil {
			return nil, errInvalidJSON
		}
		key, ok := keyToken.(string)
		if !ok {
			return nil, errInvalidJSON
		}
		if _, exists := out[key]; exists {
			return nil, errInvalidJSON
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, errInvalidJSON
		}
		out[key] = raw
	}
	end, err := dec.Token()
	if err != nil {
		return nil, errInvalidJSON
	}
	if delim, ok := end.(json.Delim); !ok || delim != '}' {
		return nil, errInvalidJSON
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errTrailingJSON
	}
	return out, nil
}

// DecodeStrictObject decodes one JSON object with duplicate and trailing data
// rejection. It is used by the relay authentication stream parser.
func DecodeStrictObject(data []byte) (map[string]json.RawMessage, error) {
	return decodeObject(data)
}

func decodeString(raw json.RawMessage) (string, error) {
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", errInvalidJSON
	}
	return value, nil
}

func decodeInteger(raw json.RawMessage) (int64, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return 0, errInvalidJSON
	}
	number, ok := value.(json.Number)
	if !ok {
		return 0, errInvalidJSON
	}
	out, err := number.Int64()
	if err != nil {
		return 0, errInvalidJSON
	}
	return out, nil
}
