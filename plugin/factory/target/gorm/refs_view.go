// Copyright 2026 The Protobuf Project authors.
// SPDX-License-Identifier: Apache-2.0

package gorm

// refs_view.go decides how the converters map a resource-reference column of
// a table that is not itself a resource: a value object, stored as a sub-row
// of the resource that carries it. The repositories map a resource's own
// references, but they write and read a value object's row only through its
// converters, so a reference there is the converters' to map or nobody's.
// It maps as the repositories map a resource's: a reference to a top-level
// resource stores the referenced id, and one to a nested resource, whose name
// cannot be rebuilt from its last id, stores the name whole.

import (
	"strings"

	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"

	"github.com/the-protobuf-project/protokit/schema"
)

// valueObjectRef reports how col, a reference column of t, maps in the
// converters. ok is false when t is a resource, whose references stay with
// the repositories. collection is the referenced resource's collection
// ("robots") when the stored value is its bare id, "" when it is the name
// whole.
func valueObjectRef(db *schema.Database, t *schema.Table, col *schema.Column) (collection string, ok bool) {
	if t.Source == nil || resourcePattern(t.Source.Options()) != "" {
		return "", false
	}
	for _, s := range db.Schemas {
		for _, target := range s.Tables {
			if target.Source == nil || (target.LocalName != col.FKModel && target.ModelName != col.FKModel) {
				continue
			}
			p := resourcePattern(target.Source.Options())
			if strings.Count(p, "{") == 1 && strings.HasSuffix(p, "}") && !strings.HasPrefix(p, "{") {
				return strings.TrimSuffix(p[:strings.Index(p, "{")], "/"), true
			}
			return "", true
		}
	}
	return "", true
}

// resourcePattern is the first google.api.resource pattern in opts, "" when
// there is none.
func resourcePattern(opts proto.Message) string {
	if opts == nil || !proto.HasExtension(opts, annotations.E_Resource) {
		return ""
	}
	rd, _ := proto.GetExtension(opts, annotations.E_Resource).(*annotations.ResourceDescriptor)
	if len(rd.GetPattern()) == 0 {
		return ""
	}
	return rd.GetPattern()[0]
}

// refLines renders a value object's reference column both ways: FromProto
// stores the id (or the name whole), ToProto rebuilds the name. mField and
// getter are the model field and proto getter expressions; ptr says the
// column is a *string; assign renders the ToProto assignment of an
// expression that is set (see convertView's assignPB).
func refLines(collection, mField, getter string, ptr bool, assign func(string) []string) (from, to []string) {
	val := getter
	if collection != "" {
		val = "refID(" + getter + ")"
	}
	name := func(v string) string {
		if collection == "" {
			return v
		}
		return `"` + collection + `/" + ` + v
	}
	indent := func(lines []string) []string {
		out := make([]string, len(lines))
		for i, l := range lines {
			out[i] = "\t" + l
		}
		return out
	}
	if ptr {
		from = []string{mField + " = toPtr(" + val + ")"}
		to = append([]string{"if " + mField + " != nil && *" + mField + " != \"\" {"}, indent(assign(name("*"+mField)))...)
	} else {
		from = []string{mField + " = " + val}
		to = append([]string{"if " + mField + " != \"\" {"}, indent(assign(name(mField)))...)
	}
	return from, append(to, "}")
}
