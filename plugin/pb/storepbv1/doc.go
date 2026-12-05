// Package storepbv1 is the store.v1 option vocabulary at its GitHub import
// path. It forwards to the Buf SDK package, which owns the registration.
package storepbv1

//go:generate go run ../../../internal/aliasgen -pkg storepbv1 -out aliases.go buf.build/gen/go/the-protobuf-project/store/protocolbuffers/go/store/v1 buf.build/gen/go/the-protobuf-project/store/grpc/go/store/v1/storev1grpc
