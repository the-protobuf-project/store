// Copyright 2026 The Protobuf Project authors.
// SPDX-License-Identifier: Apache-2.0

package gorm

// protobuf_view.go prepares the protobuf.go template view: for every table
// built from a proto message, a pair of mappers between the proto type and the
// GORM model (<Model>ToProto / <Model>FromProto), plus per-enum value mappers.
// The converters cover the mechanical field mass — scalars, enums, temporals,
// arrays, JSON, and belongs-to value objects on the read side. They do NOT
// invent data or wiring the schema cannot know:
//
//   - synthesized columns (surrogate ids, audit timestamps) are never set from
//     proto input; audit timestamps still render back out;
//   - a resource's own reference columns (google.api.resource_reference) are
//     skipped in both directions — resource-name↔id mapping stays with the
//     caller (the repositories); a value object's are mapped here, since its
//     row is written and read only through these converters (refs_view.go);
//   - relationalized sub-rows (value objects) are rendered ToProto from their
//     preloaded associations, but FromProto graph wiring (fresh ids + FK
//     assignment + insert order) stays with the caller, composing each
//     sub-row's own FromProto.
//
// All rendering decisions are made here; protobuf.go.tpl is presentation only.

import (
	"sort"
	"strings"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/the-protobuf-project/protokit/header"
	"github.com/the-protobuf-project/protokit/naming"
	"github.com/the-protobuf-project/protokit/schema"
	"github.com/the-protobuf-project/store/plugin/factory/provenance"
	"github.com/the-protobuf-project/store/plugin/factory/target/dtzone"
	"github.com/the-protobuf-project/store/plugin/factory/target/gopkg"
	"github.com/the-protobuf-project/store/plugin/factory/target/types"
)

// pbIndex resolves proto descriptors to protogen types (Go idents) across every
// file in the codegen request, dependencies included, so converter output can
// reference the exact generated Go types (including google.type WKTs).
type pbIndex struct {
	msgs  map[protoreflect.FullName]*protogen.Message
	enums map[protoreflect.FullName]*protogen.Enum
	names gopkg.Names
}

func newPbIndex(p *protogen.Plugin) *pbIndex {
	idx := &pbIndex{
		msgs:  map[protoreflect.FullName]*protogen.Message{},
		enums: map[protoreflect.FullName]*protogen.Enum{},
		names: gopkg.Index(p),
	}
	var walk func(msgs []*protogen.Message)
	walk = func(msgs []*protogen.Message) {
		for _, m := range msgs {
			idx.msgs[m.Desc.FullName()] = m
			for _, e := range m.Enums {
				idx.enums[e.Desc.FullName()] = e
			}
			walk(m.Messages)
		}
	}
	for _, f := range p.Files {
		walk(f.Messages)
		for _, e := range f.Enums {
			idx.enums[e.Desc.FullName()] = e
		}
	}
	return idx
}

// convImports accumulates the import lines convert.go needs, aliasing a path
// whose package name differs from its last segment.
type convImports struct {
	std   map[string]string // path -> alias ("" = none)
	third map[string]string
	names gopkg.Names
}

func newConvImports(names gopkg.Names) *convImports {
	return &convImports{std: map[string]string{}, third: map[string]string{}, names: names}
}

func (ci *convImports) addStd(path string) { ci.std[path] = "" }

// add records an import of path and returns the qualifier converter code uses
// for it — the package name protoc-gen-go declared there, which is the path's
// last segment only when go_package carried no ";name" suffix.
func (ci *convImports) add(path string) string {
	ci.third[path] = ci.names.Alias(path)
	return ci.names.Of(path)
}

// render emits the grouped import block (stdlib, then third-party), matching
// the hand-written convention models.go uses.
func (ci *convImports) render() string {
	group := func(m map[string]string) []string {
		paths := make([]string, 0, len(m))
		for p := range m {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		lines := make([]string, 0, len(paths))
		for _, p := range paths {
			if a := m[p]; a != "" {
				lines = append(lines, a+" \""+p+"\"")
			} else {
				lines = append(lines, "\""+p+"\"")
			}
		}
		return lines
	}
	std, third := group(ci.std), group(ci.third)
	if len(std) == 0 && len(third) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("import (\n")
	for _, l := range std {
		b.WriteString("\t" + l + "\n")
	}
	if len(std) > 0 && len(third) > 0 {
		b.WriteByte('\n')
	}
	for _, l := range third {
		b.WriteString("\t" + l + "\n")
	}
	b.WriteString(")")
	return b.String()
}

type convEnumPair struct{ ModelConst, PbConst string }

type convEnum struct {
	LocalName string // model Go enum type
	PbType    string // qualified proto enum type
	Pairs     []convEnumPair
}

type convModel struct {
	Name      string // model LocalName
	PbType    string // qualified proto message type
	ToLines   []string
	FromLines []string
	ToSkip    string // aggregated note of fields ToProto does not map
	FromSkip  string // aggregated note of fields FromProto does not map
}

// helperNeeds tracks which shared helper groups the schema's converters use, so
// convert.go only carries the helpers (and imports) it references. The Val
// variants are the NOT NULL forms of the temporal codecs; EnumCSV is the
// repeated-enum ↔ comma-joined-names codec.
type helperNeeds struct {
	Ptr, Ts, Date, Tod, Dur, JSON    bool
	Doc                              bool // a document column <-> its message, as protojson
	Dec                              bool // google.type.Decimal <-> NUMERIC, as its decimal string
	Ref                              bool // a value object's reference <-> the referenced id
	DT                               bool // google.type.DateTime <-> TIMESTAMPTZ
	Interval                         bool // google.type.Interval <-> TEXT "start/end"
	Any                              bool // google.protobuf.Any <-> JSONB, as its type URL and bytes
	DateVal, TodVal, DurVal, EnumCSV bool
}

// convertView assembles the template data for one schema's convert.go, or nil
// when no table in the schema maps to a proto message.
func convertView(idx *pbIndex, db *schema.Database, s *schema.Schema, pkg string, typeOf types.TypeOf) (map[string]any, error) {
	imports := newConvImports(idx.names)
	var needs helperNeeds
	emittedEnums := map[string]string{} // enum ProtoName -> model LocalName

	var enums []convEnum
	for _, e := range schemaEnums(s) {
		pbEnum := idx.enums[protoreflect.FullName(e.ProtoName)]
		if pbEnum == nil {
			continue
		}
		ce := convEnum{
			LocalName: e.LocalName,
			PbType:    imports.add(string(pbEnum.GoIdent.GoImportPath)) + "." + pbEnum.GoIdent.GoName,
		}
		for _, ev := range e.Values {
			pv := matchEnumValue(pbEnum, ev)
			if pv == nil {
				continue
			}
			ce.Pairs = append(ce.Pairs, convEnumPair{
				ModelConst: e.LocalName + naming.PascalGo(strings.ToLower(ev.Name)),
				PbConst:    imports.add(string(pv.GoIdent.GoImportPath)) + "." + pv.GoIdent.GoName,
			})
		}
		if len(ce.Pairs) > 0 {
			enums = append(enums, ce)
			emittedEnums[e.ProtoName] = e.LocalName
		}
	}

	var models []convModel
	for _, t := range s.Tables {
		if t.Source == nil {
			continue
		}
		msg := idx.msgs[t.Source.FullName()]
		if msg == nil {
			continue
		}
		pbPkg := imports.add(string(msg.GoIdent.GoImportPath))
		cm := convModel{
			Name:   t.LocalName,
			PbType: pbPkg + "." + msg.GoIdent.GoName,
		}
		fieldsByName := map[protoreflect.Name]*protogen.Field{}
		for _, f := range msg.Fields {
			fieldsByName[f.Desc.Name()] = f
		}
		bts, _ := AssocPlan(db, s, t)
		var toSkips, fromSkips []string

		for _, col := range t.Columns {
			if col.Source == nil {
				continue // synthesized (surrogate id, audit column with no proto field)
			}
			f := fieldsByName[col.Source.Name()]
			if f == nil {
				continue
			}
			mField := "m." + gormFieldName(col)
			pField := "out." + f.GoName
			getter := "pb.Get" + f.GoName + "()"

			// assignPB renders the ToProto assignment of expr to this field.
			//
			// A oneof member has no struct field of its own: protoc-gen-go puts it
			// behind a wrapper on the oneof's interface field, so `out.Duration = …`
			// does not compile where the generated type is
			// `&Availability_Duration{Duration: …}`. Every branch below assigns
			// through here rather than writing pField, so a type that gains a oneof
			// case cannot quietly go back to emitting the flat form — which is how
			// the well-known types came to, having each returned early before
			// reaching the oneof handling further down.
			//
			// unset is the literal an absent value compares equal to: "nil" for the
			// pointer-valued well-known types, "0" for an enum. Only a set arm is
			// assigned, or an unset one would clobber the arm that actually holds the
			// value. Pass "" when the caller has already guarded expr.
			assignPB := func(expr, unset string) []string {
				w := oneofWrap(imports, f)
				if w == nil {
					return []string{pField + " = " + expr}
				}
				wrap := func(v string) string {
					return "out." + w.oneofField + " = &" + w.wrapper + "{" + f.GoName + ": " + v + "}"
				}
				if unset == "" {
					return []string{wrap(expr)}
				}
				return []string{
					"if v := " + expr + "; v != " + unset + " {",
					"\t" + wrap("v"),
					"}",
				}
			}

			// Resource references first: their columns are FKs, not data this
			// converter can invent. Relationalized sub-rows (message-typed fields)
			// are handled after the column loop, off the association plan — their
			// FK columns are synthesized and usually carry no Source.
			if col.FKModel != "" {
				if f.Desc.Kind() == protoreflect.MessageKind {
					continue
				}
				// A value object's reference: nobody else maps it (refs_view.go).
				typ := goType(col, typeOf)
				if collection, ok := valueObjectRef(db, t, col); ok && (typ == "string" || typ == "*string") && !f.Desc.IsList() {
					needs.Ptr = needs.Ptr || typ == "*string"
					if collection != "" {
						needs.Ref = true
						imports.addStd("strings")
					}
					from, to := refLines(collection, mField, getter, typ == "*string", func(e string) []string { return assignPB(e, "") })
					cm.FromLines = append(cm.FromLines, from...)
					cm.ToLines = append(cm.ToLines, to...)
					continue
				}
				fromSkips = append(fromSkips, string(col.Source.Name())+" (resource reference)")
				toSkips = append(toSkips, string(col.Source.Name())+" (resource reference)")
				continue
			}

			// A repeated enum is stored as a comma-joined list of proto value
			// names in a nullable text column. Detected off the proto field —
			// the IR may have already flattened the column to a plain string.
			if f.Desc.IsList() && f.Enum != nil {
				if goType(col, typeOf) != "*string" {
					toSkips, fromSkips = skipBoth(toSkips, fromSkips, col)
					continue
				}
				needs.EnumCSV = true
				imports.addStd("fmt")
				imports.addStd("strings")
				pbType := imports.add(string(f.Enum.GoIdent.GoImportPath)) + "." + f.Enum.GoIdent.GoName
				cm.FromLines = append(cm.FromLines, mField+" = enumsToCSV("+getter+")")
				cm.ToLines = append(cm.ToLines, pField+" = enumsFromCSV["+pbType+"]("+mField+", "+pbType+"_value)")
				continue
			}

			// Single-valued enums map through the schema-local label mappers.
			if col.Enum != nil {
				local, ok := emittedEnums[col.Enum.ProtoName]
				if !ok {
					toSkips = append(toSkips, string(col.Source.Name())+" (enum)")
					fromSkips = append(fromSkips, string(col.Source.Name())+" (enum)")
					continue
				}
				if col.Optional {
					cm.FromLines = append(cm.FromLines, mField+" = "+local+"PtrFromProto("+getter+")")
					cm.ToLines = append(cm.ToLines, assignPB(local+"PtrToProto("+mField+")", "0")...)
				} else {
					cm.FromLines = append(cm.FromLines, mField+" = "+local+"FromProto("+getter+")")
					cm.ToLines = append(cm.ToLines, assignPB(local+"ToProto("+mField+")", "0")...)
				}
				continue
			}

			// Message-mapped temporals and JSON.
			switch col.Type {
			case schema.TypeTimestamp:
				// A google.type.DateTime (a civil time with a zone or offset)
				// is stored as the instant it denotes.
				if fullNameOf(f) == "google.type.DateTime" && !col.AutoCreate && !col.AutoUpdate {
					needs.DT = true
					imports.add("google.golang.org/genproto/googleapis/type/datetime")
					imports.add("google.golang.org/protobuf/types/known/durationpb")
					imports.addStd("time")
					imports.addStd("strings")
					imports.addStd("fmt")
					// The zone it was written in rides in the companion column
					// (package dtzone); without one, the instant reads as UTC.
					zone := "nil"
					if zc := dtzone.Of(t, col); zc != nil {
						zone = "m." + gormFieldName(zc)
						cm.FromLines = append(cm.FromLines, zone+" = dtZoneOf("+getter+")")
					}
					if col.Optional {
						cm.FromLines = append(cm.FromLines, mField+" = dtToGo("+getter+")")
						cm.ToLines = append(cm.ToLines, assignPB("goToDt("+mField+", "+zone+")", "nil")...)
					} else {
						cm.FromLines = append(cm.FromLines, mField+" = dtToGoVal("+getter+")")
						cm.ToLines = append(cm.ToLines, assignPB("goToDt(&"+mField+", "+zone+")", "nil")...)
					}
					continue
				}
				if fullNameOf(f) != "google.protobuf.Timestamp" {
					toSkips, fromSkips = skipBoth(toSkips, fromSkips, col)
					continue
				}
				needs.Ts = true
				imports.add("google.golang.org/protobuf/types/known/timestamppb")
				imports.addStd("time")
				if col.AutoCreate || col.AutoUpdate {
					// DB-managed: render out, never set from input.
					cm.ToLines = append(cm.ToLines, assignPB(tsOut(col, mField), "nil")...)
					continue
				}
				if col.Optional {
					cm.FromLines = append(cm.FromLines, mField+" = tsToGo("+getter+")")
				} else {
					cm.FromLines = append(cm.FromLines, mField+" = tsToGoVal("+getter+")")
				}
				cm.ToLines = append(cm.ToLines, assignPB(tsOut(col, mField), "nil")...)
				continue
			case schema.TypeDate:
				if fullNameOf(f) != "google.type.Date" {
					toSkips, fromSkips = skipBoth(toSkips, fromSkips, col)
					continue
				}
				imports.add("google.golang.org/genproto/googleapis/type/date")
				imports.addStd("time")
				if col.Optional {
					needs.Date = true
					cm.FromLines = append(cm.FromLines, mField+" = dateToGo("+getter+")")
					cm.ToLines = append(cm.ToLines, assignPB("goToDate("+mField+")", "nil")...)
				} else {
					needs.DateVal = true
					cm.FromLines = append(cm.FromLines, mField+" = dateToGoVal("+getter+")")
					cm.ToLines = append(cm.ToLines, assignPB("goValToDate("+mField+")", "nil")...)
				}
				continue
			case schema.TypeTimeOfDay:
				if fullNameOf(f) != "google.type.TimeOfDay" {
					toSkips, fromSkips = skipBoth(toSkips, fromSkips, col)
					continue
				}
				imports.add("google.golang.org/genproto/googleapis/type/timeofday")
				imports.addStd("time")
				if col.Optional {
					needs.Tod = true
					cm.FromLines = append(cm.FromLines, mField+" = todToGo("+getter+")")
					cm.ToLines = append(cm.ToLines, assignPB("goToTod("+mField+")", "nil")...)
				} else {
					needs.TodVal = true
					cm.FromLines = append(cm.FromLines, mField+" = todToGoVal("+getter+")")
					cm.ToLines = append(cm.ToLines, assignPB("goValToTod("+mField+")", "nil")...)
				}
				continue
			case schema.TypeDuration:
				if fullNameOf(f) != "google.protobuf.Duration" {
					toSkips, fromSkips = skipBoth(toSkips, fromSkips, col)
					continue
				}
				imports.add("google.golang.org/protobuf/types/known/durationpb")
				imports.addStd("time")
				if col.Optional {
					needs.Dur = true
					cm.FromLines = append(cm.FromLines, mField+" = durToGo("+getter+")")
					cm.ToLines = append(cm.ToLines, assignPB("goToDur("+mField+")", "nil")...)
				} else {
					needs.DurVal = true
					cm.FromLines = append(cm.FromLines, mField+" = durToGoVal("+getter+")")
					cm.ToLines = append(cm.ToLines, assignPB("goValToDur("+mField+")", "nil")...)
				}
				continue
			case schema.TypeJSON:
				if col.Document && f.Message != nil {
					// A document: the message whole, as its JSON form; an
					// array of them for a repeated field.
					needs.Doc = true
					imports.add("google.golang.org/protobuf/encoding/protojson")
					imports.add("google.golang.org/protobuf/proto")
					imports.addStd("encoding/json")
					pbType := imports.add(string(f.Message.GoIdent.GoImportPath)) + "." + f.Message.GoIdent.GoName
					if f.Desc.IsList() {
						cm.FromLines = append(cm.FromLines, mField+" = docsToJSON("+getter+")")
						cm.ToLines = append(cm.ToLines, assignPB("jsonToDocs["+pbType+"]("+mField+")", "nil")...)
					} else {
						cm.FromLines = append(cm.FromLines, mField+" = docToJSON("+getter+")")
						cm.ToLines = append(cm.ToLines, assignPB("jsonToDoc["+pbType+"]("+mField+")", "nil")...)
					}
					continue
				}
				if fullNameOf(f) == "google.protobuf.Any" {
					// An Any (google.rpc.Status.details, say) is stored as its
					// own two fields, so it round-trips whether or not this
					// binary knows the type it holds.
					needs.Any = true
					imports.add("google.golang.org/protobuf/types/known/anypb")
					imports.addStd("encoding/json")
					if f.Desc.IsList() {
						cm.FromLines = append(cm.FromLines, mField+" = anysToJSON("+getter+")")
						cm.ToLines = append(cm.ToLines, assignPB("jsonToAnys("+mField+")", "nil")...)
					} else {
						cm.FromLines = append(cm.FromLines, mField+" = anyToJSON("+getter+")")
						cm.ToLines = append(cm.ToLines, assignPB("jsonToAny("+mField+")", "nil")...)
					}
					continue
				}
				if fullNameOf(f) != "google.protobuf.Struct" {
					toSkips, fromSkips = skipBoth(toSkips, fromSkips, col)
					continue
				}
				needs.JSON = true
				imports.add("google.golang.org/protobuf/types/known/structpb")
				imports.addStd("encoding/json")
				cm.FromLines = append(cm.FromLines, mField+" = structToJSON("+getter+")")
				cm.ToLines = append(cm.ToLines, assignPB("jsonToStruct("+mField+")", "nil")...)
				continue
			case schema.TypeInterval:
				// A google.type.Interval is stored as text: its two ends in
				// RFC 3339, UTC, joined by "/" -- ISO 8601's interval form, so
				// the column reads plainly and sorts by start.
				if fullNameOf(f) != "google.type.Interval" {
					toSkips, fromSkips = skipBoth(toSkips, fromSkips, col)
					continue
				}
				needs.Interval = true
				imports.add("google.golang.org/genproto/googleapis/type/interval")
				imports.add("google.golang.org/protobuf/types/known/timestamppb")
				imports.addStd("strings")
				imports.addStd("time")
				if col.Optional {
					cm.FromLines = append(cm.FromLines, "if v := intervalToGo("+getter+"); v != \"\" {", "\t"+mField+" = &v", "}")
					cm.ToLines = append(cm.ToLines, "if "+mField+" != nil {")
					for _, l := range assignPB("goToInterval(*"+mField+")", "nil") {
						cm.ToLines = append(cm.ToLines, "\t"+l)
					}
					cm.ToLines = append(cm.ToLines, "}")
				} else {
					cm.FromLines = append(cm.FromLines, mField+" = intervalToGo("+getter+")")
					cm.ToLines = append(cm.ToLines, assignPB("goToInterval("+mField+")", "nil")...)
				}
				continue
			case schema.TypeDecimal:
				// A google.type.Decimal is its decimal string, stored in the
				// NUMERIC column as written: no float in between to round it.
				if fullNameOf(f) != "google.type.Decimal" {
					toSkips, fromSkips = skipBoth(toSkips, fromSkips, col)
					continue
				}
				needs.Dec = true
				imports.add("google.golang.org/genproto/googleapis/type/decimal")
				if goType(col, typeOf) == "*string" {
					cm.FromLines = append(cm.FromLines, mField+" = decToGo("+getter+")")
					cm.ToLines = append(cm.ToLines, assignPB("goToDec("+mField+")", "nil")...)
				} else {
					cm.FromLines = append(cm.FromLines, mField+" = "+getter+".GetValue()")
					cm.ToLines = append(cm.ToLines, assignPB("goValToDec("+mField+")", "nil")...)
				}
				continue
			case schema.TypeText, schema.TypeLatLng:
				toSkips, fromSkips = skipBoth(toSkips, fromSkips, col)
				continue
			}

			// Well-known wrapper types: a nil-able scalar on both sides. The
			// pointer column preserves explicit absence; the value is copied so
			// the row never aliases proto memory.
			if wrapGo, wrapCtor := wrapperScalar(fullNameOf(f)); wrapGo != "" {
				if goType(col, typeOf) != "*"+wrapGo {
					toSkips, fromSkips = skipBoth(toSkips, fromSkips, col)
					continue
				}
				imports.add("google.golang.org/protobuf/types/known/wrapperspb")
				cm.FromLines = append(cm.FromLines,
					"if v := "+getter+"; v != nil {",
					"\tval := v.GetValue()",
					"\t"+mField+" = &val",
					"}")
				cm.ToLines = append(cm.ToLines,
					"if "+mField+" != nil {",
					"\t"+assignPB("wrapperspb."+wrapCtor+"(*"+mField+")", "")[0],
					"}")
				continue
			}

			// Scalars and scalar lists.
			protoGo := protoGoScalar(f.Desc.Kind())
			if protoGo == "" {
				toSkips, fromSkips = skipBoth(toSkips, fromSkips, col)
				continue
			}
			modelType := goType(col, typeOf)
			if f.Desc.HasOptionalKeyword() && f.Desc.Kind() != protoreflect.MessageKind {
				// A proto3 `optional` scalar is a pointer on both sides: copy it
				// through so explicit absence survives (toPtr would erase an
				// explicit zero). Width-converted or non-pointer layouts stay
				// with the caller.
				if modelType != "*"+protoGo {
					toSkips, fromSkips = skipBoth(toSkips, fromSkips, col)
					continue
				}
				cm.FromLines = append(cm.FromLines, mField+" = pb."+f.GoName)
				cm.ToLines = append(cm.ToLines, assignPB(mField, "nil")...)
				continue
			}
			if col.List {
				elem, ok := pqElem(modelType)
				if !ok {
					toSkips, fromSkips = skipBoth(toSkips, fromSkips, col)
					continue
				}
				imports.add("github.com/lib/pq")
				if elem == protoGo {
					cm.FromLines = append(cm.FromLines, mField+" = "+modelType+"("+getter+")")
					cm.ToLines = append(cm.ToLines, pField+" = []"+elem+"("+mField+")")
				} else {
					cm.FromLines = append(cm.FromLines,
						"for _, v := range "+getter+" {",
						"\t"+mField+" = append("+mField+", "+elem+"(v))",
						"}")
					cm.ToLines = append(cm.ToLines,
						"for _, v := range "+mField+" {",
						"\t"+pField+" = append("+pField+", "+protoGo+"(v))",
						"}")
				}
				continue
			}
			base := strings.TrimPrefix(modelType, "*")
			fromExpr := getter
			if base != protoGo {
				fromExpr = base + "(" + getter + ")"
			}
			toExpr := mField
			// A []byte-shaped column (schema.TypeBytes) is already nilable — like
			// goType, which never adds a "*" prefix for it — so it needs no
			// toPtr/fromPtr wrapping; a nil/empty slice already means "unset".
			if col.Optional && !strings.HasPrefix(modelType, "[]") {
				needs.Ptr = true
				fromExpr = "toPtr(" + fromExpr + ")"
				toExpr = "fromPtr(" + mField + ")"
			}
			if base != protoGo {
				toExpr = protoGo + "(" + toExpr + ")"
			}
			toLines := []string{pField + " = " + toExpr}
			if w := oneofWrap(imports, f); w != nil {
				// A oneof member has no direct struct field: assign the arm's wrapper,
				// and only for a non-zero value so unset arms don't clobber the one
				// that is set.
				zero := zeroLit(protoGo)
				if zero == "" {
					toSkips = append(toSkips, string(col.Source.Name())+" (oneof)")
					toLines = nil
				} else {
					toLines = []string{
						"if v := " + toExpr + "; v != " + zero + " {",
						"\tout." + w.oneofField + " = &" + w.wrapper + "{" + f.GoName + ": v}",
						"}",
					}
				}
			}
			if col.PrimaryKey {
				// A proto-sourced primary key renders out but is never set from
				// input — key assignment stays with the caller.
				fromSkips = append(fromSkips, string(col.Source.Name())+" (primary key)")
				cm.ToLines = append(cm.ToLines, toLines...)
				continue
			}
			cm.FromLines = append(cm.FromLines, mField+" = "+fromExpr)
			cm.ToLines = append(cm.ToLines, toLines...)
		}

		// A stored oneof discriminator ("<oneof>_case") follows whichever arm
		// the proto carries. Message arms used to set it in the repository's
		// graph writes and scalar arms not at all, so a DURATION arm was stored
		// with no case; deriving it here covers every arm on every write.
		for _, o := range msg.Oneofs {
			if o.Desc.IsSynthetic() {
				continue
			}
			var cc *schema.Column
			for _, c := range t.Columns {
				if c.Name == string(o.Desc.Name())+"_case" && c.Enum != nil {
					cc = c
				}
			}
			if cc == nil {
				continue
			}
			lines := []string{"switch pb.Get" + o.GoName + "().(type) {"}
			for _, f := range o.Fields {
				w := oneofWrap(imports, f)
				label := naming.ScreamingSnake(string(f.Desc.Name()))
				lines = append(lines, "case *"+w.wrapper+":",
					"	c := "+cc.Enum.LocalName+naming.PascalGo(strings.ToLower(label)))
				if cc.Optional {
					lines = append(lines, "	m."+gormFieldName(cc)+" = &c")
				} else {
					lines = append(lines, "	m."+gormFieldName(cc)+" = c")
				}
			}
			cm.FromLines = append(cm.FromLines, append(lines, "}")...)
		}

		// Relationalized sub-rows (value objects): their FK columns are
		// synthesized, so they pair with the proto message field by name
		// (id_document_id → id_document). ToProto renders the preloaded
		// association; FromProto graph wiring (fresh ids, FK assignment, insert
		// order) stays with the caller, composing the sub-row's own FromProto.
		for _, bt := range bts {
			fieldName := naming.StripIDSuffix(bt.Col.Name)
			f := fieldsByName[protoreflect.Name(fieldName)]
			if f == nil || f.Message == nil || bt.Target == nil || bt.Target.Source == nil ||
				string(f.Message.Desc.FullName()) != string(bt.Target.Source.FullName()) {
				continue
			}
			fromSkips = append(fromSkips, fieldName+" (sub-row graph)")
			qual := bt.Target.LocalName + "ToProto"
			if bt.CrossPkg != "" {
				imports.add(dbGoModule(db) + "/" + gopkg.Dir(db.Name) + "/" + bt.CrossPkg)
				qual = bt.CrossPkg + "." + qual
			}
			expr := qual + "(m." + bt.Field + ")"
			if w := oneofWrap(imports, f); w != nil {
				cm.ToLines = append(cm.ToLines,
					"if v := "+expr+"; v != nil {",
					"\tout."+w.oneofField+" = &"+w.wrapper+"{"+f.GoName+": v}",
					"}")
			} else {
				cm.ToLines = append(cm.ToLines, "out."+f.GoName+" = "+expr)
			}
		}

		// Has-many value objects (repeated message fields stored as child rows):
		// rendered ToProto from the preloaded association, in its loaded order.
		// FromProto leaves them to the caller like every sub-row graph.
		for _, e := range HasManyEdges(db, s, t, msg) {
			fromSkips = append(fromSkips, string(e.PBField.Desc.Name())+" (sub-row graph)")
			cm.ToLines = append(cm.ToLines,
				"for i := range m."+e.Field+" {",
				"\tout."+e.PBField.GoName+" = append(out."+e.PBField.GoName+", "+e.Child.LocalName+"ToProto(&m."+e.Field+"[i]))",
				"}")
		}

		if len(toSkips) > 0 {
			cm.ToSkip = "// not mapped here: " + strings.Join(toSkips, ", ")
		}
		if len(fromSkips) > 0 {
			cm.FromSkip = "// not mapped here: " + strings.Join(fromSkips, ", ")
		}
		models = append(models, cm)
	}

	if len(models) == 0 && len(enums) == 0 {
		return nil, nil
	}
	return map[string]any{
		"Header": provenance.Render("//", header.Info{
			PluginVersion: db.PluginVersion,
			ProtocVersion: db.ProtocVersion,
			Source:        strings.Join(s.SourceProtos(), ", "),
			Database:      db.Name,
			Schema:        s.Name,
		}),
		"Package": pkg,
		"Imports": imports.render(),
		"Enums":   enums,
		"Models":  models,
		"Needs":   needs,
	}, nil
}

// tsOut renders the ToProto expression for a timestamp column.
func tsOut(col *schema.Column, mField string) string {
	if col.Optional {
		return "goToTs(" + mField + ")"
	}
	return "goValToTs(" + mField + ")"
}

// skipBoth records a column the converters leave to the caller, in both
// directions.
func skipBoth(to, from []string, col *schema.Column) ([]string, []string) {
	n := string(col.Source.Name())
	return append(to, n), append(from, n)
}

// matchEnumValue pairs a protokit enum value with its protogen counterpart by
// recomputing the exact stored MapName protokit derives (naming.EnumLabel: the
// enum-name prefix stripped, SCREAMING_SNAKE, fitted to 63 bytes) — suffix heuristics would mispair values that are
// suffixes of one another (SMOKING vs NON_SMOKING).
func matchEnumValue(pbEnum *protogen.Enum, ev *schema.EnumValue) *protogen.EnumValue {
	enumName := string(pbEnum.Desc.Name())
	for _, pv := range pbEnum.Values {
		mapName := naming.EnumLabel(enumName, string(pv.Desc.Name()))
		if mapName == ev.MapName {
			return pv
		}
	}
	return nil
}

// oneofRef names the pieces a oneof-member assignment needs: the oneof's
// interface-typed struct field and the member's qualified wrapper type.
type oneofRef struct {
	oneofField string
	wrapper    string
}

// oneofWrap returns the wrapper reference for a real (non-synthetic) oneof
// member, or nil for plain fields. Synthetic oneofs (proto3 optional) keep
// their direct struct field.
func oneofWrap(imports *convImports, f *protogen.Field) *oneofRef {
	if f.Oneof == nil || f.Oneof.Desc.IsSynthetic() {
		return nil
	}
	pkg := imports.add(string(f.GoIdent.GoImportPath))
	return &oneofRef{
		oneofField: f.Oneof.GoName,
		wrapper:    pkg + "." + f.GoIdent.GoName,
	}
}

// zeroLit is the Go zero-value literal for a scalar proto type ("" when the
// type has no usable emptiness check, e.g. bool).
func zeroLit(protoGo string) string {
	switch protoGo {
	case "string":
		return `""`
	case "bool", "[]byte":
		return ""
	default:
		return "0"
	}
}

// wrapperScalar maps a google.protobuf wrapper message name to its Go scalar
// type and the wrapperspb constructor that rebuilds it ("" for non-wrappers).
// BytesValue is excluded: a []byte column is already nil-able.
func wrapperScalar(fullName string) (goType, ctor string) {
	switch fullName {
	case "google.protobuf.Int32Value":
		return "int32", "Int32"
	case "google.protobuf.Int64Value":
		return "int64", "Int64"
	case "google.protobuf.UInt32Value":
		return "uint32", "UInt32"
	case "google.protobuf.UInt64Value":
		return "uint64", "UInt64"
	case "google.protobuf.FloatValue":
		return "float32", "Float"
	case "google.protobuf.DoubleValue":
		return "float64", "Double"
	case "google.protobuf.BoolValue":
		return "bool", "Bool"
	case "google.protobuf.StringValue":
		return "string", "String"
	}
	return "", ""
}

// protoGoScalar maps a scalar proto kind to its generated Go type ("" for
// non-scalar kinds).
func protoGoScalar(k protoreflect.Kind) string {
	switch k {
	case protoreflect.BoolKind:
		return "bool"
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		return "int32"
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return "uint32"
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return "int64"
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return "uint64"
	case protoreflect.FloatKind:
		return "float32"
	case protoreflect.DoubleKind:
		return "float64"
	case protoreflect.StringKind:
		return "string"
	case protoreflect.BytesKind:
		return "[]byte"
	}
	return ""
}

// pqElem maps a pq array Go type to its element type.
func pqElem(t string) (string, bool) {
	switch t {
	case "pq.StringArray":
		return "string", true
	case "pq.Int64Array":
		return "int64", true
	case "pq.Int32Array":
		return "int32", true
	case "pq.Float64Array":
		return "float64", true
	case "pq.BoolArray":
		return "bool", true
	}
	return "", false
}

// fullNameOf returns the full proto name of a message-typed field's message.
func fullNameOf(f *protogen.Field) string {
	if f.Message == nil {
		return ""
	}
	return string(f.Message.Desc.FullName())
}
