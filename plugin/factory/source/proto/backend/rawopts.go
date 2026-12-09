// Copyright 2026 The Protobuf Project authors.
// SPDX-License-Identifier: Apache-2.0

package backend

// rawopts.go reads the store.v1 options added in v1.12.0 by field number
// (internal/optwire), so the reader works whether or not the pinned Buf SDK was
// generated from protos that declare them.

import (
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/the-protobuf-project/store/internal/optwire"
)

// Extension and field numbers of the options read here (protobuf/store/v1).
const (
	extTable      = 50010 // (store.v1.table)
	extColumn     = 50011 // (store.v1.column)
	extReference  = 50013 // (store.v1.reference)
	extEnum       = 50015 // (store.v1.enum)
	extEnumValue  = 50016 // (store.v1.enum_value)
	extOneof      = 50017 // (store.v1.oneof)
	tableSkipPage = 4     // TableOptions.skip_paging_index
	colNullable   = 10    // ColumnOptions.nullable
	refConstraint = 2     // ReferenceOptions.constraint
	enumStorage   = 1     // EnumOptions.storage
	enumNoDef     = 2     // EnumOptions.no_default
	valueStored   = 1     // EnumValueOptions.stored
	oneofStorage  = 1     // OneofOptions.storage

	constraintNone      = 2 // ReferenceOptions.CONSTRAINT_NONE
	enumStorageText     = 2 // ENUM_STORAGE_TEXT
	oneofStorageColumns = 2 // ONEOF_STORAGE_COLUMNS
)

// columnNullable is (store.v1.column).nullable: whether it is set, and its value.
func columnNullable(d protoreflect.FieldDescriptor) (set, nullable bool) {
	if d == nil {
		return false, false
	}
	f := optwire.Get(d.Options(), extColumn, colNullable)
	return f.Set, f.Varint != 0
}

// referenceNoConstraint reports (store.v1.reference).constraint = CONSTRAINT_NONE.
func referenceNoConstraint(d protoreflect.FieldDescriptor) bool {
	return d != nil && optwire.Get(d.Options(), extReference, refConstraint).Varint == constraintNone
}

// tableSkipPagingIndex is (store.v1.table).skip_paging_index.
func tableSkipPagingIndex(d protoreflect.MessageDescriptor) bool {
	return d != nil && optwire.Get(d.Options(), extTable, tableSkipPage).Varint != 0
}

// enumText reports (store.v1.enum).storage = ENUM_STORAGE_TEXT.
func enumText(d protoreflect.EnumDescriptor) bool {
	return d != nil && optwire.Get(d.Options(), extEnum, enumStorage).Varint == enumStorageText
}

// enumNoDefault is (store.v1.enum).no_default.
func enumNoDefault(d protoreflect.EnumDescriptor) bool {
	return d != nil && optwire.Get(d.Options(), extEnum, enumNoDef).Varint != 0
}

// enumValueStored is (store.v1.enum_value).stored.
func enumValueStored(d protoreflect.EnumValueDescriptor) string {
	if d == nil {
		return ""
	}
	return string(optwire.Get(d.Options(), extEnumValue, valueStored).Bytes)
}

// oneofColumns reports (store.v1.oneof).storage = ONEOF_STORAGE_COLUMNS.
func oneofColumns(d protoreflect.OneofDescriptor) bool {
	return d != nil && optwire.Get(d.Options(), extOneof, oneofStorage).Varint == oneofStorageColumns
}
