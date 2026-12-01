// This nested module is retired. plugin/entity and its pb packages moved into
// the root module, github.com/the-protobuf-project/store, in 4a0752d.
//
// The module path stays resolvable because the proxy still serves a
// pseudo-version from before that move, and a build list holding it next to
// the root module finds plugin/entity/pb/entitypbv1 in both ("ambiguous
// import"). This version, tagged plugin/entity/v0.1.0 on a side commit that is
// never merged, provides none of those packages: only tombstone, a package
// with no code that the root module imports under a build tag no build sets,
// so go mod tidy keeps the root's requirement on this release. Through that
// requirement minimal version selection lifts every consumer of store past the
// old pseudo-version, and the import resolves to the root module alone.
//
// See https://github.com/the-protobuf-project/store/issues/92.
module github.com/the-protobuf-project/store/plugin/entity

go 1.26.4

// Retracted: the pseudo-versions from when plugin/entity was a module of its
// own, up to v0.0.0-20260812070629-e76c7629c5d9, the one the proxy serves.

// Superseded by github.com/the-protobuf-project/store; require that instead.
retract [v0.0.0-0, v0.0.0-20260812070629-e76c7629c5d9]
