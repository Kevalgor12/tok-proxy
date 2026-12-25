package install

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/util"
)

var indentRe = regexp.MustCompile(`\n([ \t]+)"`)

// asJSON is an edit of a file that holds a JSON object. The text stays as it is when nothing
// in the object changes. When tok can't make sense of it there is an error, since writing it
// back would lose what its owner put there.
func asJSON(change func(*object) error) edit {
	return func(text string) (string, error) {
		indent := "  "
		if m := indentRe.FindStringSubmatch(text); m != nil {
			indent = m[1]
		}
		cfg := newObject()
		if err := util.DecodeJSON([]byte(text), cfg); err != nil {
			return "", err
		}
		before, err := encode(cfg, indent)
		if err == nil {
			err = change(cfg)
		}
		if err != nil {
			return "", err
		}
		after, err := encode(cfg, indent)
		if err != nil || bytes.Equal(before, after) {
			return text, err
		}
		if text == "" || strings.HasSuffix(text, "\n") {
			after = append(after, '\n')
		}
		if strings.Contains(text, "\r\n") {
			after = bytes.ReplaceAll(after, []byte("\n"), []byte("\r\n"))
		}
		return string(after), nil
	}
}

// object is a JSON object that keeps its keys in order, so that a settings file stays
// arranged as its owner left it.
type object struct {
	keys   []string
	values map[string]any
}

// newObject returns an object made of keys, each followed by its value.
func newObject(pairs ...any) *object {
	o := &object{values: map[string]any{}}
	for i := 0; i < len(pairs); i += 2 {
		o.set(pairs[i].(string), pairs[i+1])
	}
	return o
}

func (o *object) set(key string, v any) {
	if _, ok := o.values[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.values[key] = v
}

func (o *object) remove(key string) {
	delete(o.values, key)
	o.keys = slices.DeleteFunc(o.keys, func(k string) bool { return k == key })
}

// text returns the string under key, or "" when there is none.
func (o *object) text(key string) string {
	s, _ := o.values[key].(string)
	return s
}

// child returns the object under key, or a new one that isn't part of o yet.
func (o *object) child(key string) (*object, error) {
	switch v := o.values[key].(type) {
	case *object:
		return v, nil
	case nil:
		return newObject(), nil
	}
	return nil, fmt.Errorf("%q is not an object", key)
}

// list returns the list under key, which may be missing.
func (o *object) list(key string) ([]any, error) {
	switch v := o.values[key].(type) {
	case []any:
		return v, nil
	case nil:
		return nil, nil
	}
	return nil, fmt.Errorf("%q is not a list", key)
}

// drop takes the objects that pick accepts out of the list under key, and the list as well
// when that empties it. It asks pick about each object once, in order.
func (o *object) drop(key string, pick func(*object) bool) error {
	all, err := o.list(key)
	if err != nil {
		return err
	}
	var left []any
	for _, v := range all {
		if item, ok := v.(*object); !ok || !pick(item) {
			left = append(left, v)
		}
	}
	switch len(left) {
	case len(all):
	case 0:
		o.remove(key)
	default:
		o.set(key, left)
	}
	return nil
}

func (o *object) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		key, err := encode(k, "")
		if err != nil {
			return nil, err
		}
		value, err := encode(o.values[k], "")
		if err != nil {
			return nil, err
		}
		b.Write(key)
		b.WriteByte(':')
		b.Write(value)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func (o *object) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber() // keeps every digit
	v, err := decodeValue(dec)
	if err != nil {
		return err
	}
	read, ok := v.(*object)
	if !ok {
		return errors.New("not a JSON object")
	}
	*o = *read
	return nil
}

// decodeValue reads the next JSON value, with its objects as *object.
func decodeValue(dec *json.Decoder) (any, error) {
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t {
	case json.Delim('['):
		all := []any{}
		for dec.More() {
			v, err := decodeValue(dec)
			if err != nil {
				return nil, err
			}
			all = append(all, v)
		}
		_, err := dec.Token() // the closing bracket
		return all, err
	case json.Delim('{'):
		o := newObject()
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return nil, err
			}
			v, err := decodeValue(dec)
			if err != nil {
				return nil, err
			}
			o.set(key.(string), v)
		}
		_, err := dec.Token()
		return o, err
	}
	return t, nil
}

// encode returns v as JSON, without the HTML escapes Go adds by default.
func encode(v any, indent string) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", indent)
	err := enc.Encode(v)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), err
}
