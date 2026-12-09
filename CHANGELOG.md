# Changelog

All notable changes to protoc-gen-store are documented here, from v1.12.0 on.
Earlier releases are described on the [Releases page](https://github.com/the-protobuf-project/store/releases).

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and
this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [1.12.0] — 2026-12-09

Options for modelling a database that already exists the AIP way without
changing it. Every one is opt-in: with none set, the generated output is
byte-for-byte what v1.11.1 generates, which every existing golden case checks.
The cases `cms_flat` and `cms_aip` hold the same three tables written both
ways, and `TestAIPOptionsKeepSchema` requires their DDL to be identical.

### Added

- **`(entity.v1.column).parent`: a parent pattern over an existing column.**
  Names the pattern variable whose id the column already stores, so
  `customRoles/{custom_role}/grants/{grant}` uses `role_id` rather than adding
  `custom_role_id`. The paging index, the Go repositories' parent scope and the
  Rust repository use it. It is entity.v1 (a name), so every plugin over the
  protos agrees on the parent column.
- **`(store.v1.table).skip_paging_index`** leaves out the
  `(<parent>_id, <primary key>)` paging index of a nested resource.
- **`(store.v1.column).nullable`: NOT NULL apart from `field_behavior`.**
  `false` makes a column NOT NULL without `REQUIRED`, so `create_time`,
  `state` and server-defaulted fields can be `OUTPUT_ONLY` or `OPTIONAL`
  (AIP-203); `true` makes a `REQUIRED` field's column nullable. The gorm model
  doesn't validate a column as required when only `nullable: false` makes it
  NOT NULL.
- **`(store.v1.reference).constraint = CONSTRAINT_NONE`: a reference with no
  foreign key.** The field stays a typed `resource_reference`; the column is a
  plain value with no constraint, relation or index. Prisma gets a plain
  `String` scalar, since Prisma 7's `relationMode = "prisma"` is
  datasource-wide.
- **`(store.v1.enum) = {storage: ENUM_STORAGE_TEXT}` and
  `(store.v1.enum_value).stored`: enums stored as text.** A `TEXT` column
  holding each value's stored string (`"published"`), with no enum type and no
  `CHECK`. Prisma renders a documented `String`; gorm's enum constants hold the
  stored strings; the Rust repository's labels pair each value with its string.
- **`(store.v1.oneof) = {storage: ONEOF_STORAGE_COLUMNS}`: a oneof without a
  discriminator.** Each member keeps its own column and no `<oneof>_case`
  column or enum is added, for AIP-214's `expire_time` / `ttl` over an
  existing `expires_at`.
- **No default for a `REQUIRED` enum:** `(store.v1.enum).no_default` for one
  enum, or the `required_enum_default=false` plugin option for all.
- **`index_names=declared`** (prisma): a declared index or unique constraint
  name becomes `map:` in the Prisma schema, as the sql and gorm targets already
  name it.

### Fixed

- **Self-relations validate in Prisma.** A `resource_reference` to its own
  resource rendered an unnamed relation, which Prisma rejects as ambiguous; both
  sides are now named (protokit v1.4.6).
- **A declared index may name a field.** `(entity.v1.table).indexes[].columns`
  was documented as field names but matched column names; either now works.
- **The Rust repository accepts a skipped message field** (an `INPUT_ONLY`
  `google.protobuf.Duration ttl` with `(entity.v1.column).skip`) instead of
  refusing it as child-table storage.

### Changed

- protokit v1.4.6.
- The reader takes the new options by field number from the options' wire form
  (`internal/optwire`), so it reads them whichever Buf SDK is pinned. The
  `store.v1` and `entity.v1` modules gain `store/v1/enum.proto` and
  `store/v1/oneof.proto` (extensions 50015–50017) and the fields above.
