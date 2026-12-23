package main

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
)

// bencode appends the BEP 3 encoding of value, built from string, int64, []any and
// map[string]any.
func bencode(out []byte, value any) []byte {
	switch v := value.(type) {
	case string:
		out = strconv.AppendInt(out, int64(len(v)), 10)
		return append(append(out, ':'), v...)
	case int64:
		return append(strconv.AppendInt(append(out, 'i'), v, 10), 'e')
	case []any:
		out = append(out, 'l')
		for _, item := range v {
			out = bencode(out, item)
		}
		return append(out, 'e')
	case map[string]any:
		out = append(out, 'd')
		for _, key := range slices.Sorted(maps.Keys(v)) {
			out = bencode(bencode(out, key), v[key])
		}
		return append(out, 'e')
	default:
		panic(fmt.Sprintf("bencode: unsupported type %T", value))
	}
}
