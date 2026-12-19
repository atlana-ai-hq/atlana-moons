package ops

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// maxInputBytes bounds an input before it is parsed.
const maxInputBytes = 64 << 10

// Field is one input field of an operation.
type Field struct {
	Name     string `json:"name"`
	Type     string `json:"type"` // string, integer or boolean
	Required bool   `json:"required"`
}

// fieldsOf reads the fields of an input type, so the type is the only place
// they are written. A field is required unless its tag has omitempty.
func fieldsOf[I any]() ([]Field, error) {
	t := reflect.TypeFor[I]()
	if t.Kind() != reflect.Struct {
		return nil, errors.New("the input must be a struct")
	}
	out := []Field{}
	for i := range t.NumField() {
		f := t.Field(i)
		name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
		if !f.IsExported() || f.Anonymous || name == "" || name == "-" {
			return nil, fmt.Errorf("input field %s needs a json name", f.Name)
		}
		var typ string
		switch f.Type.Kind() {
		case reflect.String:
			typ = "string"
		case reflect.Int:
			typ = "integer"
		case reflect.Bool:
			typ = "boolean"
		default:
			return nil, fmt.Errorf("input field %s has an unsupported type", f.Name)
		}
		out = append(out, Field{Name: name, Type: typ, Required: opts != "omitempty"})
	}
	return out, nil
}

// decode reads raw as an I. encoding/json alone is too lenient for a policy
// boundary: it ignores case, takes the last of two equal keys and accepts
// null, so the keys are checked first.
func decode[I any](raw json.RawMessage, fields []Field) (I, error) {
	var in I
	if len(raw) > maxInputBytes {
		return in, errors.New(i18n.T("the input is too large"))
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return in, errors.New(i18n.T("the input must be one JSON object"))
	}
	seen := map[string]bool{}
	for dec.More() {
		t, err := dec.Token()
		key, isKey := t.(string)
		if err != nil || !isKey {
			return in, errors.New(i18n.T("the input isn't valid JSON"))
		}
		if !slices.ContainsFunc(fields, func(f Field) bool { return f.Name == key }) {
			return in, errors.New(i18n.Sprintf("unknown input field %q", key))
		}
		if seen[key] {
			return in, errors.New(i18n.Sprintf("input field %q is there twice", key))
		}
		seen[key] = true
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return in, errors.New(i18n.T("the input isn't valid JSON"))
		}
		if string(v) == "null" {
			return in, errors.New(i18n.Sprintf("input field %q can't be null", key))
		}
	}
	if _, err := dec.Token(); err != nil { // the closing brace
		return in, errors.New(i18n.T("the input isn't valid JSON"))
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return in, errors.New(i18n.T("the input must be one JSON object"))
	}
	for _, f := range fields {
		if f.Required && !seen[f.Name] {
			return in, errors.New(i18n.Sprintf("input field %q is required", f.Name))
		}
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		var te *json.UnmarshalTypeError
		if errors.As(err, &te) {
			for _, f := range fields {
				if f.Name == te.Field {
					return in, errors.New(i18n.Sprintf("input field %q must be of type %s", f.Name, f.Type))
				}
			}
		}
		return in, errors.New(i18n.T("the input isn't valid JSON"))
	}
	return in, nil
}
