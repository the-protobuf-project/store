// Copyright 2026 The Protobuf Project authors.
// SPDX-License-Identifier: Apache-2.0

// Package backend is this plugin's bridge to protokit: the reader that brings
// store.v1 into protokit's IR, and the layout policy resolved from store.yaml.
//
// protokit v1.2.0 replaced the old schema.Backend — which conflated reading a
// generator's annotations, deciding neutral names, and applying a config file —
// with separate seams. This package supplies this plugin's half of them; the
// neutral half is entity's (see [Readers], which composes the two):
//
//   - [Reader] is a schema.FacetReader over store.v1: it attaches the physical
//     storage options to each node as a facet (see factory/facets). It is also a
//     schema.StructureReader, for the narrow set of options protokit must act on
//     *while* building, and the run's schema.Enricher.
//   - [Layout] is a schema.LayoutResolver: the database/schema naming policy
//     that comes from store.yaml rather than from the protos.
//
// Keeping the annotation and the config apart is the point of the split. The
// annotation travels with the proto and must mean the same thing to every
// plugin; the config travels with the deployment and may legitimately differ.
package backend

import (
	"encoding/json"

	"github.com/the-protobuf-project/protokit"
	"github.com/the-protobuf-project/protokit/schema"
	"github.com/the-protobuf-project/store/plugin/factory/facets"
	"github.com/the-protobuf-project/store/plugin/factory/target/dtzone"
	"github.com/the-protobuf-project/store/plugin/pb/storepbv1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Reader brings store.v1 into the build. It reads the vocabulary into facets,
// supplies the referential actions protokit consumes mid-build, and folds this
// plugin's render-time knobs onto each database in Enrich.
//
// It carries the plugin opts (not the layout config — that is [Layout]'s) plus
// store.yaml's telemetry block, which tunes the gorm target rather than naming
// anything.
type Reader struct {
	cfg        *Config // store.yaml; read here only for its telemetry block
	goModule   string  // Go import path of the output dir (gorm migration aggregator)
	stores     bool    // gorm: also emit a typed CRUD store per resource
	telemetry  bool    // gorm: fold first-party telemetry instrumentation in
	converters bool    // gorm: also emit proto↔model converters per schema
	filters    bool    // gorm: also emit AIP filter/order specs + the filterx engines

	// gormModule / graphqlModule are the repository target's knobs: the import
	// paths of the generated gorm output and the generated GraphQL client the
	// repository adapters compose. Empty graphqlModule means gorm-only
	// repositories (the open-source posture).
	gormModule    string
	graphqlModule string
	// graphqlRootFieldPrefix is the DDN subgraph's graphqlRootFieldPrefix,
	// which the root fields the repository target names (the DDN reference
	// plugin's mutations and by-id query) carry on the wire.
	graphqlRootFieldPrefix string
	// repositoryModule is the opensearch target's repository_module opt.
	repositoryModule string
	// rustCrate is the crate opt of the Rust targets (influxdb, repository).
	rustCrate string
	// rustProtoModule is the repository target's rust_proto_module opt: the
	// Rust module holding the prost messages.
	rustProtoModule string
	// rustVisibility is the repository target's visibility opt: "pub" (the
	// default) or "crate", which renders the generated items pub(crate).
	rustVisibility string
	// noEnumDefault is the required_enum_default=false opt: a REQUIRED enum
	// column gets no database default.
	noEnumDefault bool
	// indexNames is the prisma target's index_names opt: "declared" maps each
	// declared index name, "" keeps Prisma's default names.
	indexNames string
}

// Compile-time proof that Reader satisfies all three halves of the seam.
var (
	_ schema.FacetReader          = Reader{}
	_ schema.StructureReader      = Reader{}
	_ schema.EnumStructureReader  = Reader{}
	_ schema.OneofStructureReader = Reader{}
	_ schema.Enricher             = Reader{}
)

// New builds a Reader from the resolved plugin options. The zero value
// (Reader{}) is still valid — no config, no gorm aggregator — which is all the
// non-gorm targets need.
func New(cfg *Config, goModule string, stores, telemetry, converters, filters bool) Reader {
	return Reader{cfg: cfg, goModule: goModule, stores: stores, telemetry: telemetry, converters: converters, filters: filters}
}

// WithRepositoryModules returns a copy of r carrying the repository target's
// module paths (see the gorm_module / graphql_module plugin opts).
func (r Reader) WithRepositoryModules(gormModule, graphqlModule string) Reader {
	r.gormModule, r.graphqlModule = gormModule, graphqlModule
	return r
}

// WithGraphQLRootFieldPrefix returns a copy of r carrying the repository
// target's graphql_root_field_prefix opt.
func (r Reader) WithGraphQLRootFieldPrefix(prefix string) Reader {
	r.graphqlRootFieldPrefix = prefix
	return r
}

// WithSearchModules returns a copy of r carrying the opensearch target's
// repository module path (the repository_module plugin opt).
func (r Reader) WithSearchModules(repositoryModule string) Reader {
	r.repositoryModule = repositoryModule
	return r
}

// WithRustCrate returns a copy of r carrying the influxdb target's crate name (the
// crate plugin opt).
func (r Reader) WithRustCrate(name string) Reader {
	r.rustCrate = name
	return r
}

// WithRustProtoModule returns a copy of r carrying the Rust module path of the
// prost messages (the rust_proto_module plugin opt) the lang=rust repository
// target names.
func (r Reader) WithRustProtoModule(path string) Reader {
	r.rustProtoModule = path
	return r
}

// WithRustVisibility returns a copy of r carrying the visibility of the items
// the lang=rust repository target generates (the visibility plugin opt).
func (r Reader) WithRustVisibility(v string) Reader {
	r.rustVisibility = v
	return r
}

// WithRequiredEnumDefault returns a copy of r with the required_enum_default
// opt: false leaves every REQUIRED enum column without a database default.
func (r Reader) WithRequiredEnumDefault(on bool) Reader {
	r.noEnumDefault = !on
	return r
}

// WithIndexNames returns a copy of r carrying the prisma target's index_names
// opt.
func (r Reader) WithIndexNames(v string) Reader {
	r.indexNames = v
	return r
}

// --- schema.FacetReader ---

// Key namespaces this reader's facets. It names the vocabulary, not the plugin.
func (Reader) Key() string { return facets.KeyStore }

// ReadFile contributes nothing: store.v1 has no file-level option. Grouping a
// file into a database is neutral structure and lives in (entity.v1.datasource).
func (Reader) ReadFile(protoreflect.FileDescriptor) (any, error) { return nil, nil }

// ReadMessage attaches the message's store.v1.table options, its
// store.v1.projection (with the descriptor, whose fields become the
// projection's columns), or nothing.
func (Reader) ReadMessage(d protoreflect.MessageDescriptor) (any, error) {
	if d != nil && proto.HasExtension(d.Options(), storepbv1.E_Projection) {
		return &facets.Projection{
			Options: proto.GetExtension(d.Options(), storepbv1.E_Projection).(*storepbv1.ProjectionOptions),
			Message: d,
		}, nil
	}
	if !hasStoreTable(d) {
		return nil, nil
	}
	return storeTableOpts(d), nil
}

// ReadField attaches the field's store.v1.column and store.v1.query options as
// one [facets.Field]. protokit stores one value per node, so a field carrying
// both annotations needs them bundled. Returns nothing when it carries neither.
func (Reader) ReadField(d protoreflect.FieldDescriptor) (any, error) {
	hasCol := hasStoreColumn(d)
	hasQuery := hasStoreQuery(d)
	if !hasCol && !hasQuery {
		return nil, nil
	}
	f := &facets.Field{}
	if hasCol {
		f.Column = storeColumnOpts(d)
	}
	if hasQuery {
		f.Query = storeQueryOpts(d)
	}
	return f, nil
}

// --- schema.StructureReader ---

// ReadDatasource contributes nothing: every field of the old datasource option
// was neutral structure and now lives in (entity.v1.datasource), which
// entity.Reader supplies.
func (Reader) ReadDatasource(protoreflect.FileDescriptor) schema.Datasource {
	return schema.Datasource{}
}

// ReadTable supplies only skip_paging_index: name, skip, id, timestamps, and
// indexes are all neutral structure and live in (entity.v1.table).
func (Reader) ReadTable(d protoreflect.MessageDescriptor) schema.TableStructure {
	return schema.TableStructure{SkipPagingIndex: tableSkipPagingIndex(d)}
}

// ReadColumn supplies only the referential actions — the one thing store.v1
// expresses that protokit consumes while building rather than reads afterward.
// The foreign-key column of an embedded child relation is synthesized and
// carries no descriptor of its own, so ON DELETE / ON UPDATE cannot be recovered
// from a facet after the fact and must arrive here.
//
// Name and skip are absent on purpose: they are entity.v1's.
//
// It also supplies the structure protokit decides while building a column:
// nullable (NULL / NOT NULL apart from field_behavior) and
// (store.v1.reference).constraint (a reference with no foreign key).
func (Reader) ReadColumn(d protoreflect.FieldDescriptor) schema.ColumnStructure {
	o := storeColumnOpts(d)
	cs := schema.ColumnStructure{
		OnDelete:     refAction(o.GetOnDelete()),
		OnUpdate:     refAction(o.GetOnUpdate()),
		NoConstraint: referenceNoConstraint(d),
	}
	if set, nullable := columnNullable(d); set {
		cs.Nullable = schema.NullNotNull
		if nullable {
			cs.Nullable = schema.NullNullable
		}
	}
	return cs
}

// ReadEnum reads (store.v1.enum).storage: ENUM_STORAGE_TEXT stores the enum's
// columns as TEXT.
func (Reader) ReadEnum(d protoreflect.EnumDescriptor) schema.EnumStructure {
	return schema.EnumStructure{Text: enumText(d)}
}

// ReadEnumValue reads (store.v1.enum_value).stored: the string a TEXT-stored
// enum keeps for the value.
func (Reader) ReadEnumValue(d protoreflect.EnumValueDescriptor) schema.EnumValueStructure {
	return schema.EnumValueStructure{Stored: enumValueStored(d)}
}

// ReadOneof reads (store.v1.oneof).storage: ONEOF_STORAGE_COLUMNS adds no
// discriminator column.
func (Reader) ReadOneof(d protoreflect.OneofDescriptor) schema.OneofStructure {
	return schema.OneofStructure{NoDiscriminator: oneofColumns(d)}
}

// --- schema.Enricher ---

// Enrich folds the physical rendering options into the neutral IR: per-column
// unique/index constraints and default expressions, plus the per-database knobs
// the gorm target reads back off db.Opts.
//
// It runs after facet collection, so it reads through [facets.Set] rather than
// off the descriptors — which is what lets a synthesized column, which has no
// descriptor, resolve at all.
//
// A column's SQL type is not folded in: it is not part of the neutral IR, and
// types.SQLForColumn resolves it from the same facet at render time.
func (r Reader) Enrich(ir *protokit.IR) error {
	fx := facets.New(ir)

	// Telemetry default: the telemetry plugin opt, then store.yaml's telemetry:
	// block overrides. Metrics and logs default on when telemetry itself is on.
	telOn, telMetrics, telLogs := r.telemetry, true, true
	if r.cfg != nil && r.cfg.Telemetry != nil {
		if r.cfg.Telemetry.Enabled != nil {
			telOn = *r.cfg.Telemetry.Enabled
		}
		if r.cfg.Telemetry.Metrics != nil {
			telMetrics = *r.cfg.Telemetry.Metrics
		}
		if r.cfg.Telemetry.Logs != nil {
			telLogs = *r.cfg.Telemetry.Logs
		}
	}

	// Outbox companions are synthesized before the column pass so they are
	// enriched like any other table, and before index finalization so their
	// declared index is named and ordered alongside every other one.
	appendOutboxTables(ir, fx)

	// Projection tables likewise: each target renders them as ordinary tables.
	if err := appendProjectionTables(ir, fx); err != nil {
		return err
	}

	// A DateTime keeps its zone in a companion column (see package dtzone),
	// synthesized here so every target emits and migrates it like any other.
	for _, db := range ir.Databases {
		for _, s := range db.Schemas {
			for _, t := range s.Tables {
				dtzone.Add(t)
			}
		}
	}

	for _, db := range ir.Databases {
		for _, s := range db.Schemas {
			for _, t := range s.Tables {
				for _, c := range t.Columns {
					enrichColumn(t, c, fx.Column(c))
					r.dropEnumDefault(c, fx.Column(c))
				}
			}
		}
		// Stamp the gorm target's render-time knobs onto the neutral IR. protokit
		// never interprets these; the generator's own targets read them back off
		// db.Opts.
		if db.Opts == nil {
			db.Opts = map[string]string{}
		}
		db.Opts["go_module"] = r.goModule
		db.Opts["stores"] = boolStr(r.stores)
		db.Opts["converters"] = boolStr(r.converters)
		db.Opts["telemetry"] = boolStr(telOn)
		db.Opts["telemetry_metrics"] = boolStr(telMetrics)
		db.Opts["telemetry_logs"] = boolStr(telLogs)
		db.Opts["filters"] = boolStr(r.filters)
		db.Opts["gorm_module"] = r.gormModule
		db.Opts["graphql_module"] = r.graphqlModule
		if r.graphqlRootFieldPrefix != "" {
			db.Opts["graphql_root_field_prefix"] = r.graphqlRootFieldPrefix
		}
		db.Opts["repository_module"] = r.repositoryModule
		if r.rustCrate != "" {
			db.Opts["rust_crate"] = r.rustCrate
		}
		if r.rustProtoModule != "" {
			db.Opts["rust_proto_module"] = r.rustProtoModule
		}
		if r.rustVisibility != "" {
			db.Opts["rust_visibility"] = r.rustVisibility
		}
		if r.indexNames != "" {
			db.Opts["index_names"] = r.indexNames
		}
		if r.cfg != nil && len(r.cfg.ReferenceServices) > 0 {
			b, err := json.Marshal(r.cfg.ReferenceServices)
			if err != nil {
				return err
			}
			db.Opts["reference_services"] = string(b)
		}
	}
	return nil
}

// enrichColumn folds store.v1.column's constraint rendering onto one column:
// unique/index are additive, and a non-empty default_value overrides the AIP enum
// default protokit may have set.
func enrichColumn(t *schema.Table, c *schema.Column, o *storepbv1.ColumnOptions) {
	if v := o.GetDefaultValue(); v != "" {
		c.Default = v
	}
	if o.GetUnique() {
		c.Unique = true
	}
	if o.GetIndex() {
		c.Index = true
		indexColumn(t, c)
	}
}

// dropEnumDefault removes the default protokit gives a REQUIRED enum column
// (its first value) when the enum says (store.v1.enum).no_default or the run
// sets required_enum_default=false. An explicit default_value stays.
func (r Reader) dropEnumDefault(c *schema.Column, o *storepbv1.ColumnOptions) {
	if c.Enum == nil || c.Default == "" || o.GetDefaultValue() != "" || len(c.Enum.Values) == 0 {
		return
	}
	if !r.noEnumDefault && (c.Source == nil || !enumNoDefault(c.Source.Enum())) {
		return
	}
	first := c.Enum.Values[0]
	if c.Default == first.Name || (c.Enum.Text && c.Default == first.MapName) {
		c.Default = ""
	}
}

// indexColumn records a column-level index request as a real single-column entry
// in t.Indexes. Column.Index alone only ever reached the GORM struct tag, so an
// index declared that way existed for AutoMigrate users and silently not for
// anyone applying the SQL or Prisma output. Running during enrichment puts the
// index in place before protokit's finalizeIndexes, so it is auto-named and
// suppresses the redundant foreign-key index the same way a declared composite
// does.
//
// Redundant requests are dropped rather than emitted: PostgreSQL already indexes
// primary-key and unique columns, and a B-tree serves its leftmost prefix, so a
// composite index starting with this column covers single-column lookups too.
// Emitting them anyway would cost writes and storage for no read benefit — and,
// under AutoMigrate, one extra catalog round trip per index on every boot.
func indexColumn(t *schema.Table, c *schema.Column) {
	if c.PrimaryKey || c.Unique {
		return
	}
	for _, idx := range t.Indexes {
		if len(idx.Columns) > 0 && idx.Columns[0] == c.Name {
			return
		}
	}
	t.Indexes = append(t.Indexes, &schema.Index{Columns: []string{c.Name}})
}

// boolStr renders a bool as the "true"/"false" tokens db.Opts stores.
func boolStr(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

// refAction converts a store.v1.ReferentialAction to its SQL clause form.
func refAction(a storepbv1.ReferentialAction) string {
	switch a {
	case storepbv1.ReferentialAction_REFERENTIAL_ACTION_CASCADE:
		return "CASCADE"
	case storepbv1.ReferentialAction_REFERENTIAL_ACTION_RESTRICT:
		return "RESTRICT"
	case storepbv1.ReferentialAction_REFERENTIAL_ACTION_SET_NULL:
		return "SET NULL"
	case storepbv1.ReferentialAction_REFERENTIAL_ACTION_SET_DEFAULT:
		return "SET DEFAULT"
	case storepbv1.ReferentialAction_REFERENTIAL_ACTION_NO_ACTION:
		return "NO ACTION"
	default:
		return ""
	}
}

// --- option accessors (safe empty value when the extension or descriptor is absent) ---

func hasStoreTable(d protoreflect.MessageDescriptor) bool {
	return d != nil && proto.HasExtension(d.Options(), storepbv1.E_Table)
}

func hasStoreColumn(d protoreflect.FieldDescriptor) bool {
	return d != nil && proto.HasExtension(d.Options(), storepbv1.E_Column)
}

func hasStoreQuery(d protoreflect.FieldDescriptor) bool {
	return d != nil && proto.HasExtension(d.Options(), storepbv1.E_Query)
}

func storeTableOpts(d protoreflect.MessageDescriptor) *storepbv1.TableOptions {
	if d == nil || !proto.HasExtension(d.Options(), storepbv1.E_Table) {
		return &storepbv1.TableOptions{}
	}
	return proto.GetExtension(d.Options(), storepbv1.E_Table).(*storepbv1.TableOptions)
}

func storeColumnOpts(d protoreflect.FieldDescriptor) *storepbv1.ColumnOptions {
	if d == nil || !proto.HasExtension(d.Options(), storepbv1.E_Column) {
		return &storepbv1.ColumnOptions{}
	}
	return proto.GetExtension(d.Options(), storepbv1.E_Column).(*storepbv1.ColumnOptions)
}

func storeQueryOpts(d protoreflect.FieldDescriptor) *storepbv1.QueryOptions {
	if d == nil || !proto.HasExtension(d.Options(), storepbv1.E_Query) {
		return &storepbv1.QueryOptions{}
	}
	return proto.GetExtension(d.Options(), storepbv1.E_Query).(*storepbv1.QueryOptions)
}
