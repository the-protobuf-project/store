// Package tombstone is the only package of the retired module
// github.com/the-protobuf-project/store/plugin/entity at v0.1.0.
//
// plugin/entity and plugin/entity/pb/entitypbv1 belong to the root module,
// github.com/the-protobuf-project/store; import them from there. The root
// module imports this package under a build tag no build sets, so go mod tidy
// keeps its requirement on this release, and that requirement is what moves
// consumers past the old pseudo-version that also provides entitypbv1 (#92).
package tombstone
