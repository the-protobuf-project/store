// Copyright 2026 The Protobuf Project authors.
// SPDX-License-Identifier: Apache-2.0

package repository

// gorm_view.go prepares the per-schema names.go / mask.go / gorm.go views. The
// intricate per-column pieces (reference name↔id mapping, mutable write-back)
// are rendered here as code fragments; the templates splice them.

import (
	"fmt"
	"strings"

	"github.com/the-protobuf-project/protokit/naming"
	"github.com/the-protobuf-project/protokit/schema"
	"github.com/the-protobuf-project/store/plugin/factory/target/dtzone"
)

// gormResourceView is the adapter-facing view of one resource, embedding the
// neutral resourceView the interface template also uses.
type gormResourceView struct {
	resourceView
	Store string // generated store constructor, e.g. "NewMemberStore"

	HasEtag   bool
	EtagField string // gorm model field, e.g. "Etag"; pointer-typed when EtagPtr
	EtagPtr   bool
	// EtagColumn is the etag column name, rewritten by soft delete and
	// undelete as any other write would.
	EtagColumn string
	// UpdateTimeColumn is the auto-update timestamp column, "" when there is
	// none. Soft delete sets it to the instant it sets delete_time, so a
	// change feed reading by update time sees the delete as the write it is.
	UpdateTimeColumn string
	// ExpireTimeColumn is AIP-164's expire_time (Expiring only).
	ExpireTimeColumn string

	PKField string // gorm model field of the surrogate key, e.g. "ID"
	// NameKeyed reports a nested resource, whose rows are found by name and
	// whose row created with a caller-chosen id gets a surrogate key of its
	// own (see resource.nameKeyed). KeyColumn is the column rows are found
	// by: the name column then, the surrogate key otherwise.
	NameKeyed bool
	KeyColumn string

	// Name codec inputs.
	Vars               []string // pattern variable names, e.g. organisation, member
	VarList            string   // comma-joined Vars for parameter lists
	FormatExpr         string   // rendered name-building expression
	CollectionsExpr    string   // quoted, comma-joined own collections for SplitName
	ParentCollExpr     string   // likewise for the parent name (parented only)
	ParentVarList      string   // comma-joined parent vars (parented only)
	ParentFKField      string   // gorm model field of the parent FK, e.g. "OrganisationID"
	ParentFKColumn     string   // parent FK column name, e.g. "organisation_id"
	ParentAssigns      []string // every ancestor FK assignment from the split parent name
	GQLParentAssigns   []string // the same wiring on the client CreateInput
	FormatCallParented string   // Format call from parentIDs + id (parented only)
	FormatCallRoot     string   // Format call from the bare id (root only)
	// ParentLinks re-point the ancestor columns of nested ancestors at their
	// rows, looked up by name (linkParents); empty when every ancestor is
	// keyed by its bare id.
	ParentLinks []string
	// ParentScopeSQL is the List scope under a nested parent, as a Go string
	// literal awaiting the name match's operator: the parent's row is found
	// by name. "" when the parent is keyed by its bare id.
	ParentScopeSQL string
	// OwnCollection is the resource's own collection ("events"), and
	// NameColumnSQL its qualified name column: a List under a parent with a
	// "-" in it matches the records' names (repox.NameMatch).
	OwnCollection string
	NameColumnSQL string

	// Rendered fragments.
	RefsCreate     []string // set model ref columns from the incoming proto
	RefsToProto    []string // decorate the proto with formatted reference names
	MutableAssigns []string // write-back of mutable columns onto the loaded row
	OutputAssigns  []string // UpdateOutputOnly: masked write-back of server-owned columns
	MaskFields     []maskFieldView

	// Value-object fragments (see vo_view.go).
	HasVOs       bool
	Preloads     string // .Preload chain for get/list/update reads
	ReadPreloads []readPreload
	// FieldColumns are the row's columns by the top-level proto field each
	// stores, which a List under a read mask leaves out of its SELECT.
	FieldColumns     []fieldColumns
	VOCreates        []string // create-in-transaction fragments
	VOStaleVars      []string // stale-id declarations inside the update transaction
	VOUpdates        []string // masked replace fragments
	VOStaleDels      []string // stale-row deletions after the row update
	VODeleteCleanups []string // VO-row removals inside the delete transaction
	VOMaskLines      []string // VO merge lines spliced into apply<X>Mask
	CrossVOPkgs      []string // cross-schema gorm packages the fragments reference

	// Deep value-object graphs (graph.go); empty for resources without one, so
	// their output is unchanged.
	DeepAfterCreates []string // has-many writes after the resource insert
	DeepDetach       []string // association clears before the row update
	DeletePreloads   string   // .Preload chain Delete needs to walk the graph
	NeedsClause      bool     // fragments use gorm.io/gorm/clause

	// Joins are the repeated references kept in join tables (joins.go);
	// InTx reports a create that writes more than its row (value objects or
	// join rows), and so runs in a transaction.
	Joins []joinView
	InTx  bool

	// RequiredDocs are the REQUIRED fields stored as document columns, NOT
	// NULL: a write without one is refused before the database sees it.
	RequiredDocs []string

	// StoreGet is the store method get reads one row by, through a Store
	// decorator: GetByName for a resource found by name, else GetByID.
	StoreGet string
}

// nameExpr renders the Go expression building the resource name of segs from
// the split ids held in the variable ids, e.g.
// "shelves/"+ids[0]+"/books/"+ids[1].
func nameExpr(segs []patternSegment, ids string) string {
	parts := make([]string, 0, len(segs))
	for i, seg := range segs {
		lead := "/"
		if i == 0 {
			lead = ""
		}
		parts = append(parts, fmt.Sprintf("%q+%s[%d]", lead+seg.Collection+"/", ids, i))
	}
	return strings.Join(parts, "+")
}

// maskFieldView is one mutable proto field in the generated mask-apply.
type maskFieldView struct {
	Path    string // proto field name, e.g. "display_name"
	GoField string // proto Go field, e.g. "DisplayName"
	Message bool   // message-typed: matched by GroupTouched (prefix) semantics
	// Oneof is the Go name of the containing oneof ("EndForm"), empty for a
	// plain field. A oneof member has no struct field of its own — protoc-gen-go
	// puts it behind a wrapper on the oneof field — so the mask assigns the
	// whole oneof rather than the member.
	Oneof string
	// Paths lists every arm's proto field name when Oneof is set: touching any
	// arm replaces the whole oneof, because it holds at most one member.
	Paths []string
	// Presence marks a proto3 `optional` scalar: protoc-gen-go gives it a
	// pointer field, so the mask copies the field itself (nil included) rather
	// than its getter's dereferenced value.
	Presence bool
}

// gormResourceViews builds the adapter views for schema s in table order.
func gormResourceViews(pb *pbIndex, db *schema.Database, s *schema.Schema, resources map[*schema.Table]*resource, ifaceViews []resourceView) ([]gormResourceView, error) {
	rs := sortedResources(s, resources)
	out := make([]gormResourceView, 0, len(rs))
	gormPkg := gormModelsQual(pb, s, naming.GoPackage(s.Name))
	for i, r := range rs {
		v := gormResourceView{
			resourceView: ifaceViews[i],
			Store:        "New" + r.Table.LocalName + "Store",
		}
		if r.Cols.PK != nil {
			v.PKField = gormField(r.Cols.PK)
		} else {
			return nil, fmt.Errorf("repository: %s has no generated surrogate key (id strategy required)", r.Table.ProtoMessage)
		}
		v.NameKeyed, v.KeyColumn = r.nameKeyed(), keyColumn(r)
		if r.Cols.Etag != nil {
			v.HasEtag, v.EtagField, v.EtagPtr = true, gormField(r.Cols.Etag), r.Cols.Etag.Optional
			v.EtagColumn = r.Cols.Etag.Name
		}
		for _, c := range r.Table.Columns {
			if c.AutoUpdate {
				v.UpdateTimeColumn = c.Name
			}
		}
		if c := r.Cols.ExpireTime; c != nil {
			v.ExpireTimeColumn = c.Name
		}
		var formatParts, collections []string
		for _, seg := range r.Segments {
			varName := naming.Camel(seg.Var)
			v.Vars = append(v.Vars, varName)
			formatParts = append(formatParts, fmt.Sprintf("%q+\"/\"+%s", seg.Collection, varName))
			collections = append(collections, fmt.Sprintf("%q", seg.Collection))
		}
		v.VarList = strings.Join(v.Vars, ", ")
		v.FormatExpr = strings.Join(formatParts, "+\"/\"+")
		v.CollectionsExpr = strings.Join(collections, ", ")
		v.OwnCollection = r.Segments[len(r.Segments)-1].Collection
		v.NameColumnSQL = qualifiedIdent(r.Schema.Name, r.Table.Name) + "." + quoteIdent(nameColumn(r))
		if v.Parented {
			v.ParentCollExpr = strings.Join(collections[:len(collections)-1], ", ")
			v.ParentVarList = strings.Join(v.Vars[:len(v.Vars)-1], ", ")
			v.ParentFKField = gormFieldName(r.ParentFK, false)
			v.ParentFKColumn = r.ParentFK
			for _, a := range r.AncestorFKs {
				v.ParentAssigns = append(v.ParentAssigns,
					fmt.Sprintf("m.%s = parentIDs[%d]", gormFieldName(a.Column, false), a.Index))
				if a.Nested != nil {
					v.ParentLinks = append(v.ParentLinks, fmt.Sprintf(
						"if m.%s, err = repox.RowKey(ctx, db, `%s`, %s, ids[%d]); err != nil {\n\t\treturn err\n\t}",
						gormFieldName(a.Column, false), qualifiedIdent(a.Nested.Schema.Name, a.Nested.Table.Name),
						nameExpr(r.Segments[:a.Index+1], "ids"), a.Index))
				}
			}
			if p := r.Parent; p != nil && p.nameKeyed() && r.ParentFK != "" {
				v.ParentScopeSQL = fmt.Sprintf("`%s IN (SELECT %s FROM %s WHERE %s `",
					quoteIdent(r.ParentFK), quoteIdent(p.Cols.PK.Name), qualifiedIdent(p.Schema.Name, p.Table.Name), quoteIdent(p.Cols.NameKey.Name))
			}
			args := make([]string, 0, len(r.Segments))
			for i := range r.Segments[:len(r.Segments)-1] {
				args = append(args, fmt.Sprintf("parentIDs[%d]", i))
			}
			v.FormatCallParented = fmt.Sprintf("Format%sName(%s)", r.Table.LocalName, strings.Join(append(args, "id"), ", "))
		} else {
			v.FormatCallRoot = fmt.Sprintf("Format%sName(id)", r.Table.LocalName)
		}
		for _, c := range r.Cols.Refs {
			ref, ok := refFragments(pb, db, resources, r, c)
			if !ok {
				continue // nested-resource reference: Tier-2 territory
			}
			v.RefsCreate = append(v.RefsCreate, ref.create)
			v.RefsToProto = append(v.RefsToProto, ref.toProto)
		}
		v.MutableAssigns, v.MaskFields = mutableFragments(pb, db, resources, r)
		for _, c := range serverOwned(r) {
			f := gormField(c)
			line := fmt.Sprintf("existing.%s = next.%s", f, f)
			if zc := dtzone.Of(r.Table, c); dtzone.Is(c) && zc != nil {
				z := gormField(zc)
				line += fmt.Sprintf("\n\t\t\texisting.%s = next.%s", z, z)
			}
			v.OutputAssigns = append(v.OutputAssigns,
				fmt.Sprintf("if repox.InMask(paths, %q) {\n\t\t\t%s\n\t\t}", protoField(c), line))
		}
		if msg := pb.msgs[r.Table.Source.FullName()]; msg != nil {
			for _, c := range oneofCases(pb, r.Table, msg) {
				f := gormFieldName(c.Column.Name, false)
				v.MutableAssigns = append(v.MutableAssigns, fmt.Sprintf("existing.%s = next.%s", f, f))
			}
		}
		vg := voGormFragments(gormPkg, r)
		gg := graphGormFragments(gormPkg, r)
		v.HasVOs = len(r.VOs) > 0 || len(r.Graph) > 0
		v.Preloads = vg.Preloads + gg.Preloads
		v.ReadPreloads = append(append([]readPreload(nil), vg.ReadPreloads...), gg.ReadPreloads...)
		v.FieldColumns = fieldColumnsOf(r)
		v.VOCreates = vg.Creates
		v.VOStaleVars = vg.StaleVars
		v.VOUpdates = vg.Updates
		v.VOStaleDels = vg.StaleDels
		v.VODeleteCleanups = vg.DeleteCleanups
		v.VOMaskLines = vg.MaskLines
		v.CrossVOPkgs = vg.CrossPkgs
		// A oneof can mix value objects with inline columns (RFC 7953's span is
		// a CalendarTime or a Duration). Both paths assign the whole oneof, so
		// without this the two would emit the same `merged.Span = in.Span`
		// twice, under different halves of the condition. Fold the inline arms'
		// paths into the VO group and drop the duplicate entry.
		oneofs := vg.MaskOneofs
		for k, i := range gg.MaskOneofs {
			if oneofs == nil {
				oneofs = map[string]int{}
			}
			oneofs[k] = len(vg.MaskLines) + i
		}
		v.VOCreates = append(v.VOCreates, gg.BeforeCreates...)
		v.VOStaleVars = append(v.VOStaleVars, gg.StaleVars...)
		v.VOUpdates = append(v.VOUpdates, gg.Updates...)
		v.VOStaleDels = append(v.VOStaleDels, gg.StaleDels...)
		v.VODeleteCleanups = append(v.VODeleteCleanups, gg.DeleteCleanups...)
		v.VOMaskLines = append(v.VOMaskLines, gg.MaskLines...)
		v.CrossVOPkgs = append(v.CrossVOPkgs, gg.CrossPkgs...)
		v.DeepAfterCreates = gg.AfterCreates
		v.DeepDetach = append(vg.Detach, gg.Detach...)
		if len(r.Graph) > 0 {
			v.DeletePreloads = v.Preloads
		}
		v.NeedsClause = gg.NeedsClause
		v.MaskFields, v.VOMaskLines = mergeOneofMasks(v.MaskFields, v.VOMaskLines, oneofs)
		v.RequiredDocs = requiredDocs(r)
		v.StoreGet = "GetByID"
		if v.NameKeyed {
			v.StoreGet = "GetBy" + gormFieldName(r.Cols.NameKey.Name, false)
		}
		v.Joins = joinViews(r)
		v.InTx = v.HasVOs || len(v.Joins) > 0
		for _, j := range v.Joins {
			v.MaskFields = append(v.MaskFields, maskFieldView{Path: j.Field, GoField: j.GoField})
		}
		out = append(out, v)
	}
	return out, nil
}

// requiredDocs returns the proto fields of r's REQUIRED document columns.
func requiredDocs(r *resource) []string {
	var out []string
	for _, c := range r.Table.Columns {
		if c.Document && c.NotNull && c.Source != nil && c.Source.ContainingMessage().FullName() == r.Table.Source.FullName() {
			out = append(out, string(c.Source.Name()))
		}
	}
	return out
}

// nameColumn is the column holding r's full resource name.
func nameColumn(r *resource) string {
	switch {
	case r.Cols.NameKey != nil:
		return r.Cols.NameKey.Name
	case r.Cols.Name != nil:
		return r.Cols.Name.Name
	}
	return "name"
}

// refFragment holds the rendered pieces for one root-resource reference column.
type refFragment struct{ create, toProto string }

// refFragments renders the name↔bare-id mapping for a reference column. Only
// references to ROOT resources (single-segment patterns) are generated — a
// nested resource's name cannot be rebuilt from the stored leaf id alone, so
// those stay with Tier-2 overrides, mirroring the gorm converters' contract.
func refFragments(pb *pbIndex, db *schema.Database, resources map[*schema.Table]*resource, r *resource, c *schema.Column) (refFragment, bool) {
	target := findResourceByModel(db, resources, c.FKModel)
	if target == nil {
		return refFragment{}, false
	}
	field := gormField(c)                     // e.g. "UserID"
	acc := "in.Get" + pbGoField(pb, c) + "()" // e.g. in.GetUser()
	outField := "out." + pbGoField(pb, c)
	var frag refFragment
	if len(target.Segments) > 1 {
		// A nested resource's name cannot be rebuilt from its last id, so it
		// is stored whole, as written.
		if c.Optional {
			frag.create = fmt.Sprintf("if v := %s; v != \"\" {\n\t\tm.%s = repox.Ptr(v)\n\t}", acc, field)
			frag.toProto = fmt.Sprintf("if m.%s != nil {\n\t\t%s = *m.%s\n\t}", field, outField, field)
		} else {
			frag.create = fmt.Sprintf("m.%s = %s", field, acc)
			frag.toProto = fmt.Sprintf("%s = m.%s", outField, field)
		}
		return frag, true
	}
	collection := target.Segments[0].Collection
	if c.Optional {
		frag.create = fmt.Sprintf("if v := %s; v != \"\" {\n\t\tm.%s = repox.Ptr(repox.LastSegment(v))\n\t}", acc, field)
		frag.toProto = fmt.Sprintf("if m.%s != nil && *m.%s != \"\" {\n\t\t%s = %q + *m.%s\n\t}", field, field, outField, collection+"/", field)
	} else {
		frag.create = fmt.Sprintf("if v := %s; v != \"\" {\n\t\tm.%s = repox.LastSegment(v)\n\t}", acc, field)
		frag.toProto = fmt.Sprintf("if m.%s != \"\" {\n\t\t%s = %q + m.%s\n\t}", field, outField, collection+"/", field)
	}
	return frag, true
}

// mutableFragments renders the update write-back assignments and the mask
// field list for r's mutable columns. Plain columns copy from the re-converted
// model (same Go types on both sides); reference columns re-derive the bare id
// from the merged proto (the converters skip them).
func mutableFragments(pb *pbIndex, db *schema.Database, resources map[*schema.Table]*resource, r *resource) ([]string, []maskFieldView) {
	var assigns []string
	var masks []maskFieldView
	oneofSeen := map[string]int{}
	for _, c := range r.Cols.Mutable {
		pf := protoField(c)
		if c.FKModel != "" {
			target := findResourceByModel(db, resources, c.FKModel)
			if target == nil {
				continue
			}
			field := gormField(c)
			acc := "merged.Get" + pbGoField(pb, c) + "()"
			switch {
			case len(target.Segments) > 1 && c.Optional:
				// Nested: stored whole, as written (see refFragments).
				assigns = append(assigns, fmt.Sprintf("if v := %s; v != \"\" {\n\t\t\texisting.%s = repox.Ptr(v)\n\t\t} else {\n\t\t\texisting.%s = nil\n\t\t}", acc, field, field))
			case len(target.Segments) > 1:
				assigns = append(assigns, fmt.Sprintf("existing.%s = %s", field, acc))
			case c.Optional:
				assigns = append(assigns, fmt.Sprintf("if v := %s; v != \"\" {\n\t\t\texisting.%s = repox.Ptr(repox.LastSegment(v))\n\t\t} else {\n\t\t\texisting.%s = nil\n\t\t}", acc, field, field))
			default:
				assigns = append(assigns, fmt.Sprintf("existing.%s = repox.LastSegment(%s)", field, acc))
			}
		} else {
			field := gormField(c)
			assigns = append(assigns, fmt.Sprintf("existing.%s = next.%s", field, field))
			if zc := dtzone.Of(r.Table, c); dtzone.Is(c) && zc != nil {
				// The zone the DateTime was written in travels with it.
				z := gormField(zc)
				assigns = append(assigns, fmt.Sprintf("existing.%s = next.%s", z, z))
			}
		}
		mv := maskFieldView{
			Path:    pf,
			GoField: pbGoField(pb, c),
			Message: isMessageField(c),
			Oneof:   pbOneofField(pb, c),
		}
		mv.Presence = mv.Oneof == "" && !mv.Message && c.Source != nil && c.Source.HasOptionalKeyword() && !c.Source.IsList()
		if mv.Oneof != "" {
			// One entry per oneof, not per member: the assignment replaces the
			// whole oneof, so emitting it for each arm would repeat the same
			// line. The first member seen carries the group and collects every
			// arm's path into the condition.
			if i, ok := oneofSeen[mv.Oneof]; ok {
				masks[i].Paths = append(masks[i].Paths, pf)
				continue
			}
			oneofSeen[mv.Oneof] = len(masks)
			mv.Paths = []string{pf}
		}
		masks = append(masks, mv)
	}
	return assigns, masks
}

// mergeOneofMasks folds inline-column oneof arms into the value-object mask line
// for the same oneof, so each oneof is assigned exactly once.
//
// voOneofs maps a oneof's Go name to the index of its line in voLines. An arm
// whose oneof has no VO line is left alone — it is a oneof of inline columns
// only, and its own entry is the only one that will assign it.
func mergeOneofMasks(masks []maskFieldView, voLines []string, voOneofs map[string]int) ([]maskFieldView, []string) {
	if len(voOneofs) == 0 {
		return masks, voLines
	}
	kept := masks[:0]
	for _, m := range masks {
		i, ok := voOneofs[m.Oneof]
		if m.Oneof == "" || !ok {
			kept = append(kept, m)
			continue
		}
		var conds []string
		for _, p := range m.Paths {
			conds = append(conds, fmt.Sprintf("repox.GroupTouched(paths, %q)", p))
		}
		voLines[i] = strings.Replace(voLines[i], "if ", "if "+strings.Join(conds, " || ")+" || ", 1)
	}
	return kept, voLines
}

// findResourceByModel resolves a reference column's target resource anywhere
// in the database by its singular model name.
func findResourceByModel(db *schema.Database, resources map[*schema.Table]*resource, model string) *resource {
	for _, s := range db.Schemas {
		for _, t := range s.Tables {
			if t.LocalName == model || t.ModelName == model {
				if r, ok := resources[t]; ok {
					return r
				}
			}
		}
	}
	return nil
}

// protoField is the proto field name behind a column (its Source name), or the
// column name for synthesized columns.
func protoField(c *schema.Column) string {
	if c.Source != nil {
		return string(c.Source.Name())
	}
	return c.Name
}

// isMessageField reports whether the column's proto field is message-typed
// (dates, structs, nested messages) — mask-matched with prefix semantics.
func isMessageField(c *schema.Column) bool {
	return c.Source != nil && c.Source.Message() != nil
}

// pbGoField is the generated PROTO Go field for a column — resolved from
// protogen's authoritative GoName (protoc-gen-go does not Go-normalize
// initialisms: avatar_url → AvatarUrl, never AvatarURL), with a plain
// per-part capitalization fallback for fields protogen didn't load.
// pbOneofField returns the Go name of the real oneof containing c's proto
// field, or "" when the field is not a oneof member.
//
// Synthetic oneofs are excluded: proto3 `optional` is modelled as a one-member
// oneof, but protoc-gen-go still emits a plain pointer field for it, so it is
// assigned directly like any other column.
func pbOneofField(pb *pbIndex, c *schema.Column) string {
	if c.Source == nil {
		return ""
	}
	m, ok := pb.msgs[c.Source.ContainingMessage().FullName()]
	if !ok {
		return ""
	}
	for _, f := range m.Fields {
		if f.Desc.FullName() != c.Source.FullName() {
			continue
		}
		if f.Oneof == nil || f.Oneof.Desc.IsSynthetic() {
			return ""
		}
		return f.Oneof.GoName
	}
	return ""
}

func pbGoField(pb *pbIndex, c *schema.Column) string {
	if c.Source != nil {
		if m, ok := pb.msgs[c.Source.ContainingMessage().FullName()]; ok {
			for _, f := range m.Fields {
				if f.Desc.FullName() == c.Source.FullName() {
					return f.GoName
				}
			}
		}
	}
	parts := strings.Split(protoField(c), "_")
	var b strings.Builder
	for _, p := range parts {
		if p == "" {
			continue
		}
		b.WriteString(strings.ToUpper(p[:1]) + p[1:])
	}
	return b.String()
}

// gormField is the generated gorm model's Go field for a column, mirroring the
// gorm target's naming (FK columns carry an ID suffix even when the column
// name doesn't).
func gormField(c *schema.Column) string { return gormFieldName(c.Name, c.FKModel != "") }

func gormFieldName(col string, isFK bool) string {
	return naming.PascalGo(naming.FKFieldBase(col, isFK))
}

// fieldColumns is one top-level proto field's columns on the resource row.
type fieldColumns struct {
	Field   string
	Columns []string
}

// fieldColumnsOf groups r's row columns by the top-level field of the
// resource message each was built from. The key and the name are left out --
// every read needs them -- and so is any column no field owns.
func fieldColumnsOf(r *resource) []fieldColumns {
	var out []fieldColumns
	at := map[string]int{}
	for _, c := range r.Table.Columns {
		if c.Source == nil || c == r.Cols.PK || c == r.Cols.Name {
			continue
		}
		if c.Source.ContainingMessage().FullName() != r.Table.Source.FullName() {
			continue
		}
		f := string(c.Source.Name())
		if f == "name" {
			continue
		}
		i, ok := at[f]
		if !ok {
			i = len(out)
			at[f] = i
			out = append(out, fieldColumns{Field: f})
		}
		out[i].Columns = append(out[i].Columns, c.Name)
	}
	return out
}
