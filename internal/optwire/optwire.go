// Copyright 2026 The Protobuf Project authors.
// SPDX-License-Identifier: Apache-2.0

// Package optwire reads option fields by number from their wire form, so a
// reader can use an option the pinned Buf SDK's generated types don't declare
// yet. Fields the SDK knows are marshalled as usual and the ones it doesn't
// are kept as unknown fields and marshalled unchanged, so the wire form of an
// options message carries both, whichever SDK the binary was built with.
package optwire

import (
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

// Field is the last value of one field of a message's wire form.
type Field struct {
	Set    bool
	Varint uint64
	Bytes  []byte
}

// Scan returns the last value of field num in b. The options read through it
// are scalars, or messages set once, so the last occurrence is the value.
func Scan(b []byte, num protowire.Number) Field {
	var out Field
	for len(b) > 0 {
		n, typ, l := protowire.ConsumeTag(b)
		if l < 0 {
			return out
		}
		b = b[l:]
		switch typ {
		case protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return out
			}
			if n == num {
				out = Field{Set: true, Varint: v}
			}
			b = b[m:]
		case protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return out
			}
			if n == num {
				out = Field{Set: true, Bytes: append([]byte(nil), v...)}
			}
			b = b[m:]
		default:
			m := protowire.ConsumeFieldValue(n, typ, b)
			if m < 0 {
				return out
			}
			b = b[m:]
		}
	}
	return out
}

// Extension is the wire form of extension num on an options message (a
// descriptor's Options()), nil when it is absent.
func Extension(opts proto.Message, num protowire.Number) []byte {
	if opts == nil {
		return nil
	}
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(opts)
	if err != nil {
		return nil
	}
	return Scan(b, num).Bytes
}

// Get is field field of extension ext on opts.
func Get(opts proto.Message, ext, field protowire.Number) Field {
	return Scan(Extension(opts, ext), field)
}
