// Package entitypbv1 is the entity.v1 option vocabulary at its GitHub import
// path. It forwards to the Buf SDK package, which owns the registration.
package entitypbv1

//go:generate go run ../../../../internal/aliasgen -pkg entitypbv1 -out aliases.go buf.build/gen/go/the-protobuf-project/store/protocolbuffers/go/entity/v1
