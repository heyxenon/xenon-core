package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

// Ordered is a JSON object that keeps its keys in the file's order.
type Ordered[T any] []Named[T]

// Named is one key of an Ordered object, with its value.
type Named[T any] struct {
	Name  string
	Value T
}

func (o *Ordered[T]) UnmarshalJSON(data []byte) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if start, err := d.Token(); err != nil || start != json.Delim('{') {
		return errors.New("want an object of names and values")
	}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return err
		}
		name := key.(string)
		var value T
		if err := d.Decode(&value); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		*o = append(*o, Named[T]{name, value})
	}
	return nil
}
