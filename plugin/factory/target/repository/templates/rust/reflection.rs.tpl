{{.Header}}

//! Build-script support for the repositories of this tree: compiles the prost
//! messages they name from a descriptor set, deriving
//! `prost_reflect::ReflectMessage`, which the repositories read them through.
//!
//! It is not a module of the crate. Include it from your `build.rs`, with
//! `prost`, `prost-build` and `prost-types` as build-dependencies:
//!
//! ```ignore
//! #[path = "<out>/reflection.rs"]
//! mod reflection;
//!
//! fn main() -> std::io::Result<()> {
//!     reflection::compile(
//!         &mut prost_build::Config::new(),
//!         "descriptor.binpb",
//!         "crate::DESCRIPTOR_POOL",
//!     )
//! }
//! ```

use prost::Message;
use prost_types::{DescriptorProto, FileDescriptorSet, MessageOptions};

/// The proto packages holding the messages the repositories name.
{{.PackageList}}

/// Compiles every file of the descriptor set at `descriptor_set` (a path
/// relative to the package root, as `buf build -o` writes it) with `config`.
/// Each message of [`PACKAGES`], nested ones included, derives
/// `prost_reflect::ReflectMessage` against `descriptor_pool`, the path of a
/// static `prost_reflect::DescriptorPool` decoded from the same set.
{{.Vis}} fn compile(
    config: &mut prost_build::Config,
    descriptor_set: &str,
    descriptor_pool: &str,
) -> std::io::Result<()> {
    println!("cargo:rerun-if-changed={descriptor_set}");
    let fds = FileDescriptorSet::decode(std::fs::read(descriptor_set)?.as_slice())?;
    for file in fds.file.iter().filter(|f| PACKAGES.contains(&f.package())) {
        for message in &file.message_type {
            reflect(config, file.package(), message, descriptor_pool);
        }
    }
    config.compile_fds(fds)
}

/// Derives `ReflectMessage` on `message`, declared in `scope`, and on the
/// messages nested in it; map entries are no messages of their own in prost.
fn reflect(
    config: &mut prost_build::Config,
    scope: &str,
    message: &DescriptorProto,
    descriptor_pool: &str,
) {
    let name = format!("{scope}.{}", message.name());
    config
        .type_attribute(&name, "#[derive(::prost_reflect::ReflectMessage)]")
        .type_attribute(
            &name,
            format!(r#"#[prost_reflect(message_name = "{name}")]"#),
        )
        .type_attribute(
            &name,
            format!(r#"#[prost_reflect(descriptor_pool = "{descriptor_pool}")]"#),
        );
    for nested in &message.nested_type {
        let options = nested.options.as_ref();
        if !options.is_some_and(MessageOptions::map_entry) {
            reflect(config, &name, nested, descriptor_pool);
        }
    }
}
