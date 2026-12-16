package welsiprt

import (
	"bytes"
	"encoding/json"
)

// Nullable represents a tri-state JSON field for PATCH semantics:
//   - Set=false: field omitted in JSON payload
//   - Set=true, Valid=false: field explicitly set to null
//   - Set=true, Valid=true: field set to Value
type Nullable[T any] struct {
	Set   bool
	Valid bool
	Value T
}

// Null returns an explicitly-null Nullable value.
func Null[T any]() Nullable[T] {
	return Nullable[T]{Set: true, Valid: false}
}

// Some returns a present non-null Nullable value.
func Some[T any](v T) Nullable[T] {
	return Nullable[T]{Set: true, Valid: true, Value: v}
}

// IsZero reports whether the field was omitted from JSON (supports encoding/json omitzero).
func (n Nullable[T]) IsZero() bool {
	return !n.Set
}

// ValueOr returns Value when Valid is true, otherwise fallback.
func (n Nullable[T]) ValueOr(fallback T) T {
	if n.Valid {
		return n.Value
	}
	return fallback
}

// Ptr returns a pointer to a copy of Value when Valid is true, or nil otherwise.
func (n Nullable[T]) Ptr() *T {
	if !n.Valid {
		return nil
	}
	v := n.Value
	return &v
}

// UnmarshalJSON decodes a tri-state JSON field, distinguishing omitted, null, and concrete values.
func (n *Nullable[T]) UnmarshalJSON(data []byte) error {
	n.Set = true
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		var zero T
		n.Valid = false
		n.Value = zero
		return nil
	}
	var v T
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return err
	}
	n.Valid = true
	n.Value = v
	return nil
}

// MarshalJSON encodes Nullable[T] as null when unset/invalid or as Value when Valid is true.
func (n Nullable[T]) MarshalJSON() ([]byte, error) {
	if !n.Set || !n.Valid {
		return []byte("null"), nil
	}
	return json.Marshal(n.Value)
}
