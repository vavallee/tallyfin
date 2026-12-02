package config

import (
	"fmt"
	"reflect"
)

// Setting is one row of the configuration dump: a variable and its value.
type Setting struct{ Name, Value string }

// settable is implemented by Secret and Keyring.
type settable interface{ IsSet() bool }

// Dump lists every setting for the Help & Info page, in field order. A field
// not tagged secret:"false" shows only "configured" or "not set", so a field
// added without tags is redacted rather than shown.
func (c Config) Dump() []Setting {
	v := reflect.ValueOf(c)
	t := v.Type()
	rows := make([]Setting, 0, t.NumField())
	for i := range t.NumField() {
		field := t.Field(i)
		rows = append(rows, Setting{Name: field.Tag.Get("env"), Value: dumpValue(field, v.Field(i))})
	}
	return rows
}

func dumpValue(field reflect.StructField, value reflect.Value) string {
	if field.Tag.Get("secret") == "false" {
		return fmt.Sprint(value.Interface())
	}
	if s, ok := value.Interface().(settable); ok && s.IsSet() {
		return "configured"
	}
	return "not set"
}
