package corgi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

var errStrictJSON = errors.New("not strict JSON")

// strictJSON decodes one JSON value and rejects what encoding/json would
// silently change: invalid Unicode and duplicate keys. Numbers outside binary64
// are errors.
func strictJSON(raw []byte) (any, error) {
	if !utf8.Valid(raw) || !json.Valid(raw) || hasLoneSurrogate(raw) {
		return nil, errStrictJSON
	}
	return strictValue(json.NewDecoder(bytes.NewReader(raw)))
}

func strictValue(dec *json.Decoder) (any, error) {
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('{'):
		return strictObject(dec)
	case json.Delim('['):
		list := []any{}
		for dec.More() {
			value, err := strictValue(dec)
			if err != nil {
				return nil, err
			}
			list = append(list, value)
		}
		_, err = dec.Token()
		return list, err
	}
	return token, nil
}

func strictObject(dec *json.Decoder) (any, error) {
	fields := map[string]any{}
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := token.(string)
		if _, duplicate := fields[key]; duplicate {
			return nil, errStrictJSON
		}
		if fields[key], err = strictValue(dec); err != nil {
			return nil, err
		}
	}
	_, err := dec.Token()
	return fields, err
}

// hasLoneSurrogate looks for unpaired \u escapes in valid JSON.
func hasLoneSurrogate(raw []byte) bool {
	unit := func(i int) rune {
		if i+6 > len(raw) || raw[i] != '\\' || raw[i+1] != 'u' {
			return -1
		}
		n, _ := strconv.ParseUint(string(raw[i+2:i+6]), 16, 16)
		return rune(n)
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		if utf16.IsSurrogate(unit(i)) {
			if utf16.DecodeRune(unit(i), unit(i+6)) == utf8.RuneError {
				return true
			}
			i += 6
		}
		i++
	}
	return false
}

// appendJCS writes RFC 8785 canonical JSON for a value from strictJSON.
// encoding/json sorts keys by code point, escapes U+2028 and formats numbers
// differently.
func appendJCS(b []byte, value any) []byte {
	switch v := value.(type) {
	case bool:
		return strconv.AppendBool(b, v)
	case string:
		return appendJCSString(b, v)
	case float64:
		return appendJCSNumber(b, v)
	case []any:
		b = append(b, '[')
		for i, item := range v {
			if i > 0 {
				b = append(b, ',')
			}
			b = appendJCS(b, item)
		}
		return append(b, ']')
	case map[string]any:
		return appendJCSObject(b, v)
	}
	return append(b, "null"...)
}

func appendJCSObject(b []byte, fields map[string]any) []byte {
	keys := slices.SortedFunc(maps.Keys(fields), func(x, y string) int {
		return slices.Compare(utf16.Encode([]rune(x)), utf16.Encode([]rune(y)))
	})
	b = append(b, '{')
	for i, key := range keys {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(appendJCSString(b, key), ':')
		b = appendJCS(b, fields[key])
	}
	return append(b, '}')
}

func appendJCSString(b []byte, s string) []byte {
	b = append(b, '"')
	for i := range len(s) {
		c := s[i]
		if short := strings.IndexByte("\"\\\b\f\n\r\t", c); short >= 0 {
			b = append(b, '\\', `"\bfnrt`[short])
		} else if c < 0x20 {
			b = fmt.Appendf(b, `\u%04x`, c)
		} else {
			b = append(b, c)
		}
	}
	return append(b, '"')
}

// appendJCSNumber formats numbers like ECMAScript Number::toString.
func appendJCSNumber(b []byte, f float64) []byte {
	if f == 0 {
		return append(b, '0')
	}
	if abs := math.Abs(f); abs >= 1e-6 && abs < 1e21 {
		return strconv.AppendFloat(b, f, 'f', -1, 64)
	}
	// Go pads the exponent to two digits.
	s := strconv.FormatFloat(f, 'e', -1, 64)
	return append(b, strings.Replace(s, "e-0", "e-", 1)...)
}
