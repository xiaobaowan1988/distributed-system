// Package codec is part of step 10: changing the system while it runs.
//
// During a rolling upgrade old and new nodes talk to each other, in both
// directions, for hours. The rules that keep that safe:
//
//   - A new field is optional: old data without it must still decode, so
//     it needs a default (the zero value here).
//   - A field is never reused for another meaning, and never changes type.
//   - A node that does not know a field keeps it: if an old node reads a
//     record written by a new one, changes it and writes it back, the
//     field it did not understand must survive (otherwise the new nodes'
//     data is silently lost).
//
// Decode and Encode implement the last rule for JSON: fields the Go type
// does not declare are kept in Unknown and written back.
package codec

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
)

// Unknown holds the fields a reader did not understand.
type Unknown map[string]json.RawMessage

// Decode decodes data into v (a pointer to a struct) and returns the fields
// v has no place for.
func Decode(data []byte, v any) (Unknown, error) {
	if err := json.Unmarshal(data, v); err != nil {
		return nil, err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, err
	}
	known := fieldNames(reflect.TypeOf(v).Elem())
	unk := Unknown{}
	for k, raw := range all {
		if !known[k] {
			unk[k] = raw
		}
	}
	return unk, nil
}

// Encode encodes v and adds back the unknown fields.
func Encode(v any, unk Unknown) ([]byte, error) {
	data, err := json.Marshal(v)
	if err != nil || len(unk) == 0 {
		return data, err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, err
	}
	for k, raw := range unk {
		if _, ok := all[k]; !ok {
			all[k] = raw
		}
	}
	keys := make([]string, 0, len(all))
	for k := range all {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		b.Write(kb)
		b.WriteByte(':')
		b.Write(all[k])
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

// fieldNames returns the JSON names of a struct's fields.
func fieldNames(t reflect.Type) map[string]bool {
	out := map[string]bool{}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name := f.Name
		if tag := f.Tag.Get("json"); tag != "" {
			if tag == "-" {
				continue
			}
			if n := strings.Split(tag, ",")[0]; n != "" {
				name = n
			}
		}
		out[name] = true
		out[strings.ToLower(name)] = true
	}
	return out
}
