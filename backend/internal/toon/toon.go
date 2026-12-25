package toon

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
)

// Marshal encodes v as TOON.
func Marshal(v any) (string, error) {
	var b strings.Builder
	rv := deref(reflect.ValueOf(v))
	if !rv.IsValid() {
		return "", nil
	}
	if rv.Kind() == reflect.Struct {
		if err := encodeObject(&b, rv, 0); err != nil {
			return "", err
		}
		return b.String(), nil
	}
	s, err := encodeInline(rv)
	if err != nil {
		return "", err
	}
	b.WriteString(s)
	b.WriteString("\n")
	return b.String(), nil
}

func pad(indent int) string {
	return strings.Repeat("  ", indent)
}

func deref(v reflect.Value) reflect.Value {
	for v.IsValid() && (v.Kind() == reflect.Ptr || v.Kind() == reflect.Interface) {
		if v.IsNil() {
			return reflect.Value{}
		}
		v = v.Elem()
	}
	return v
}

func encodeObject(b *strings.Builder, rv reflect.Value, indent int) error {
	t := rv.Type()
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if field.PkgPath != "" {
			continue
		}
		if jsonTagOmitted(field) {
			continue
		}
		if jsonOmitEmpty(field) && isEmptyValue(rv.Field(i)) {
			continue
		}
		if err := encodeField(b, jsonFieldName(field), rv.Field(i), indent); err != nil {
			return err
		}
	}
	return nil
}

func jsonTagOmitted(f reflect.StructField) bool {
	tag, ok := f.Tag.Lookup("json")
	if !ok {
		return false
	}
	name := strings.Split(tag, ",")[0]
	return name == "-"
}

func jsonFieldName(f reflect.StructField) string {
	tag, ok := f.Tag.Lookup("json")
	if !ok {
		return f.Name
	}
	name := strings.Split(tag, ",")[0]
	if name == "" {
		return f.Name
	}
	return name
}

func jsonOmitEmpty(f reflect.StructField) bool {
	tag, ok := f.Tag.Lookup("json")
	if !ok {
		return false
	}
	for _, part := range strings.Split(tag, ",")[1:] {
		if part == "omitempty" {
			return true
		}
	}
	return false
}

func isEmptyValue(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.String:
		return v.Len() == 0
	case reflect.Slice, reflect.Map:
		return v.Len() == 0
	case reflect.Ptr, reflect.Interface:
		return v.IsNil()
	case reflect.Bool:
		return !v.Bool()
	default:
		return false
	}
}

func encodeField(b *strings.Builder, name string, val reflect.Value, indent int) error {
	header := pad(indent) + name
	rv := deref(val)
	if !rv.IsValid() {
		b.WriteString(header + ":\n")
		return nil
	}

	switch rv.Kind() {
	case reflect.Struct:
		b.WriteString(header + ":\n")
		return encodeObject(b, rv, indent+1)
	case reflect.Map:
		b.WriteString(header + ":\n")
		return encodeMap(b, rv, indent+1)
	case reflect.Slice, reflect.Array:
		return encodeSliceField(b, header, rv, indent)
	default:
		s, err := encodeInline(rv)
		if err != nil {
			return err
		}
		b.WriteString(header + ":")
		if s != "" {
			b.WriteString(" " + s)
		}
		b.WriteString("\n")
		return nil
	}
}

func encodeSliceField(b *strings.Builder, header string, rv reflect.Value, indent int) error {
	length := rv.Len()
	if length > 0 && rv.Index(0).Kind() == reflect.Ptr {
		elems := make([]reflect.Value, 0, length)
		for i := 0; i < length; i++ {
			elems = append(elems, rv.Index(i))
		}
		return encodeElems(b, header, elems, indent)
	}

	if length == 0 {
		b.WriteString(header + "[0]:\n")
		return nil
	}

	if isScalarType(rv.Index(0).Type()) {
		b.WriteString(header + "[" + strconv.Itoa(length) + "]: ")
		vals := make([]string, 0, length)
		for i := 0; i < length; i++ {
			s, err := encodeInline(rv.Index(i))
			if err != nil {
				return err
			}
			vals = append(vals, s)
		}
		b.WriteString(strings.Join(vals, ",") + "\n")
		return nil
	}

	if elemType := rv.Index(0).Type(); elemType.Kind() == reflect.Struct {
		if fields := tabularFieldsFor(rv); len(fields) > 0 {
			return encodeTabular(b, header, rv, fields, indent)
		}
	}

	return encodeListFallback(b, header, rv, indent)
}

func encodeElems(b *strings.Builder, header string, elems []reflect.Value, indent int) error {
	if len(elems) == 0 {
		b.WriteString(header + "[0]:\n")
		return nil
	}
	if isScalarType(elems[0].Type()) {
		b.WriteString(header + "[" + strconv.Itoa(len(elems)) + "]: ")
		vals := make([]string, 0, len(elems))
		for _, e := range elems {
			s, err := encodeInline(deref(e))
			if err != nil {
				return err
			}
			vals = append(vals, s)
		}
		b.WriteString(strings.Join(vals, ",") + "\n")
		return nil
	}
	for _, e := range elems {
		if err := encodeListItem(b, header, e, indent); err != nil {
			return err
		}
	}
	return nil
}

func encodeTabular(b *strings.Builder, header string, rv reflect.Value, fields []int, indent int) error {
	elemType := rv.Type().Elem()
	b.WriteString(header + "[" + strconv.Itoa(rv.Len()) + "]{")
	names := make([]string, 0, len(fields))
	for _, idx := range fields {
		names = append(names, jsonFieldName(elemType.Field(idx)))
	}
	b.WriteString(strings.Join(names, ",") + "}:\n")

	rowPad := pad(indent + 1)
	for i := 0; i < rv.Len(); i++ {
		elem := rv.Index(i)
		cells := make([]string, 0, len(fields))
		for _, idx := range fields {
			fv := deref(elem.Field(idx))
			if fv.IsValid() && (fv.Kind() == reflect.Slice || fv.Kind() == reflect.Array) {
				cells = append(cells, "")
				continue
			}
			s, err := encodeInline(fv)
			if err != nil {
				return err
			}
			cells = append(cells, s)
		}
		b.WriteString(rowPad + strings.Join(cells, ",") + "\n")
	}
	return nil
}

func encodeListFallback(b *strings.Builder, header string, rv reflect.Value, indent int) error {
	b.WriteString(header + "[" + strconv.Itoa(rv.Len()) + "]:\n")
	for i := 0; i < rv.Len(); i++ {
		if err := encodeListItem(b, header, rv.Index(i), indent); err != nil {
			return err
		}
	}
	return nil
}

func encodeListItem(b *strings.Builder, header string, elem reflect.Value, indent int) error {
	itemPad := pad(indent + 1)
	e := deref(elem)
	if !e.IsValid() {
		b.WriteString(itemPad + "-\n")
		return nil
	}
	if e.Kind() != reflect.Struct {
		s, err := encodeInline(e)
		if err != nil {
			return err
		}
		b.WriteString(itemPad + "- " + s + "\n")
		return nil
	}

	t := e.Type()
	first := true
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if field.PkgPath != "" || jsonTagOmitted(field) {
			continue
		}
		if jsonOmitEmpty(field) && isEmptyValue(e.Field(i)) {
			continue
		}
		name := jsonFieldName(field)
		fv := deref(e.Field(i))
		if !fv.IsValid() {
			if first {
				b.WriteString(itemPad + "- " + name + ":\n")
			} else {
				b.WriteString(itemPad + "  " + name + ":\n")
			}
			first = false
			continue
		}
		if fv.Kind() == reflect.Struct || fv.Kind() == reflect.Slice ||
			fv.Kind() == reflect.Array || fv.Kind() == reflect.Map {
			if first {
				b.WriteString(itemPad + "- " + name + ":\n")
				if err := encodeNested(b, fv, indent+2); err != nil {
					return err
				}
			} else {
				b.WriteString(itemPad + "  " + name + ":\n")
				if err := encodeNested(b, fv, indent+2); err != nil {
					return err
				}
			}
			first = false
			continue
		}
		s, err := encodeInline(fv)
		if err != nil {
			return err
		}
		if first {
			b.WriteString(itemPad + "- " + name + ": " + s + "\n")
		} else {
			b.WriteString(itemPad + "  " + name + ": " + s + "\n")
		}
		first = false
	}
	return nil
}

func encodeNested(b *strings.Builder, rv reflect.Value, indent int) error {
	switch rv.Kind() {
	case reflect.Struct:
		return encodeObject(b, rv, indent)
	case reflect.Map:
		return encodeMap(b, rv, indent)
	case reflect.Slice, reflect.Array:
		if rv.Len() == 0 {
			b.WriteString(pad(indent) + "[0]:\n")
			return nil
		}
		header := ""
		if isScalarType(rv.Index(0).Type()) {
			vals := make([]string, 0, rv.Len())
			for i := 0; i < rv.Len(); i++ {
				s, err := encodeInline(rv.Index(i))
				if err != nil {
					return err
				}
				vals = append(vals, s)
			}
			b.WriteString(pad(indent) + "[" + strconv.Itoa(rv.Len()) + "]: " + strings.Join(vals, ",") + "\n")
			return nil
		}
		return encodeListFallback(b, header, rv, indent)
	default:
		s, err := encodeInline(rv)
		if err != nil {
			return err
		}
		b.WriteString(pad(indent) + s + "\n")
		return nil
	}
}

func encodeMap(b *strings.Builder, rv reflect.Value, indent int) error {
	keys := make([]string, 0, rv.Len())
	byKey := make(map[string]reflect.Value, rv.Len())
	iter := rv.MapRange()
	for iter.Next() {
		k := fmt.Sprintf("%v", iter.Key().Interface())
		keys = append(keys, k)
		byKey[k] = iter.Value()
	}
	sort.Strings(keys)

	for _, k := range keys {
		if err := encodeField(b, escapeString(k), byKey[k], indent); err != nil {
			return err
		}
	}
	return nil
}

func encodeInline(v reflect.Value) (string, error) {
	if !v.IsValid() {
		return "", nil
	}
	switch v.Kind() {
	case reflect.String:
		return escapeString(v.String()), nil
	case reflect.Bool:
		return strconv.FormatBool(v.Bool()), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(v.Int(), 10), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.FormatUint(v.Uint(), 10), nil
	case reflect.Float32, reflect.Float64:
		return strconv.FormatFloat(v.Float(), 'g', -1, 64), nil
	default:
		return "", fmt.Errorf("toon: cannot inline value of kind %s", v.Kind())
	}
}

func isScalarType(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.String, reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	default:
		return false
	}
}

func tabularFieldsFor(rv reflect.Value) []int {
	if rv.Len() == 0 {
		return nil
	}
	t := rv.Type().Elem()
	if t.Kind() != reflect.Struct {
		return nil
	}

	idx := make([]int, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.PkgPath != "" || jsonTagOmitted(f) {
			continue
		}
		ft := f.Type
		for ft.Kind() == reflect.Ptr {
			ft = ft.Elem()
		}
		if isScalarType(ft) {
			idx = append(idx, i)
			continue
		}
		if jsonOmitEmpty(f) && ft.Kind() == reflect.Slice && isScalarType(ft.Elem()) {
			for row := 0; row < rv.Len(); row++ {
				if rv.Index(row).Field(i).Len() > 0 {
					return nil
				}
			}
			idx = append(idx, i)
			continue
		}
		return nil
	}
	if len(idx) == 0 {
		return nil
	}
	return idx
}

func escapeString(s string) string {
	if !needsQuoting(s) {
		return s
	}
	data, err := json.Marshal(s)
	if err != nil {
		return strconv.Quote(s)
	}
	return string(data)
}

func needsQuoting(s string) bool {
	if s == "" {
		return false
	}
	if strings.TrimSpace(s) != s {
		return true
	}
	return strings.ContainsAny(s, "\n\r\"{},:")
}
