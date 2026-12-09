// Copyright 2026 The Protobuf Project authors.
// SPDX-License-Identifier: Apache-2.0

//! Compiles the library protos into prost messages that derive
//! `prost_reflect::ReflectMessage`, from the committed descriptor set (no
//! protoc), with the helper the repository target writes beside the generated
//! crate: regenerate the set with
//! `buf build --path examples/proto/library/v1/library.proto --exclude-source-info -o examples/library-rust/library.binpb`.

#[path = "../generated/rust/repository/library/reflection.rs"]
mod reflection;

fn main() -> std::io::Result<()> {
    // prost compiles every file; only library.v1's messages reflect, and only
    // they are included (src/lib.rs).
    reflection::compile(
        &mut prost_build::Config::new(),
        "library.binpb",
        "crate::DESCRIPTOR_POOL",
    )
}
