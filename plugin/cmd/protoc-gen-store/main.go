// Copyright 2026 The Protobuf Project authors.
// SPDX-License-Identifier: Apache-2.0

// Command protoc-gen-store is a protoc plugin that reads proto descriptors
// annotated with google.api.*, entity.v1.*, and store.v1.* options, then generates database
// schema artifacts for the requested backend: gorm, sql, or prisma. The generic
// IR engine lives in the protokit module; the on-chain (solidity/subgraph)
// targets ship as the separate protoc-gen-web3 plugin.
//
// # Install
//
//	go install github.com/the-protobuf-project/store/plugin/cmd/protoc-gen-store@latest
//
// # Usage via buf.gen.yaml
//
//	plugins:
//	  - local: protoc-gen-store
//	    out: generated/
//	    opt:
//	      - target=prisma   # prisma | gorm | sql
//
// # Inference priority
//
//  1. google.api.* annotations — table, column, FK inference (~80%)
//  2. entity.v1 / store.v1    — overrides: name, skip, type, unique, index
//  3. buf.gen.yaml opt:         — global defaults (target backend)
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/the-protobuf-project/protokit"
	"github.com/the-protobuf-project/protokit/factory"
	"github.com/the-protobuf-project/protokit/graphql/dialect"
	"github.com/the-protobuf-project/protokit/header"
	"github.com/the-protobuf-project/store/plugin/factory/config"
	"github.com/the-protobuf-project/store/plugin/factory/provenance"
	"github.com/the-protobuf-project/store/plugin/factory/source/proto/backend"
	"github.com/the-protobuf-project/store/plugin/factory/target/prisma"
	"github.com/the-protobuf-project/store/plugin/factory/wire"
	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/types/pluginpb"
)

// version is the build version, injected at release time via
// -ldflags "-X main.version=...".
var version = "dev"

// resolveVersion returns the build version to stamp into generated files.
// A release sets `version` via ldflags and wins outright. Otherwise we recover
// it from the build info the Go toolchain embeds: `go install …@v0.1.2` records
// the tag as the main module version, and when store is consumed as a
// dependency its module entry carries the version. Only genuine local builds
// (`go build`/`go run`, which report "(devel)") fall back to "dev".
//
// Whichever source answers, a version is spelled as Go spells it, with a
// leading "v" (see canonicalVersion): a release's ldflags carry goreleaser's
// bare "1.6.7", a `go install` the module's "v1.6.7", and a banner must not
// flip between the two with whoever regenerates.
func resolveVersion() string {
	if version != "dev" {
		return canonicalVersion(version)
	}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return version
	}
	if v := bi.Main.Version; v != "" && v != "(devel)" {
		return canonicalVersion(v)
	}
	for _, dep := range bi.Deps {
		if dep.Path == "github.com/the-protobuf-project/store" && dep.Version != "" {
			return canonicalVersion(dep.Version)
		}
	}
	return version
}

// canonicalVersion prefixes a numeric version with "v" ("1.6.7" -> "v1.6.7"),
// leaving one already prefixed, and a non-numeric one ("dev"), as it is.
func canonicalVersion(v string) string {
	if v != "" && v[0] >= '0' && v[0] <= '9' {
		return "v" + v
	}
	return v
}

func main() {
	v := resolveVersion()

	// When invoked directly with -version (not by protoc), print and exit before
	// protogen tries to read a CodeGeneratorRequest from stdin.
	if len(os.Args) == 2 && (os.Args[1] == "-version" || os.Args[1] == "--version") {
		fmt.Printf("protoc-gen-store %s\n", v)
		return
	}

	// Every generated file's banner names the tool that produced it.
	header.SetTool("protoc-gen-store")

	// flags are populated by protogen (ParamFunc maps each buf.gen.yaml opt:
	// "key=value" to flags.Set) before the Run closure reads them.
	var flags flag.FlagSet
	target := flags.String("target", "", "output backend: gorm | sql | prisma | repository | opensearch | influxdb | graphql")
	lang := flags.String("lang", "", "language to emit, among those the target supports (default: the target's own)")
	strict := flags.String("strict", "",
		"per-rule severity for schema problems: \"\"=all warn, \"true\"=all error, "+
			"or \"ref:error,collision:warn,index:error,lint:warn\"")
	config := flags.String("config", "",
		"path to an store.yaml mapping proto packages to databases/schemas")
	goModule := flags.String("go_module", "",
		"Go import path of the output directory (e.g. github.com/me/gen); the gorm "+
			"target needs it to generate the migration aggregator that imports each schema package")
	stores := flags.Bool("stores", false,
		"gorm target only: also generate a typed CRUD store per resource "+
			"(introduces a gorm.io/gorm dependency in each models package)")
	converters := flags.Bool("converters", false,
		"gorm target only: also generate proto↔model converters per schema "+
			"(<Model>ToProto / <Model>FromProto plus per-enum value mappers; introduces "+
			"a dependency on the generated proto packages)")
	telemetry := flags.Bool("telemetry", false,
		"gorm target only: fold first-party telemetry instrumentation into the "+
			"generated output — instrumented stores (with stores), a telemetry "+
			"adapter/plugin package, a filterx observer (with filters), and "+
			"Registry.Instrument. Requires go_module; generated consumers gain a "+
			"github.com/the-protobuf-project/telemetry/telemetry-go dependency. "+
			"store.yaml telemetry: and telemetry.v1's (telemetry.v1.telemetry) annotations tune it further")
	filters := flags.Bool("filters", false,
		"gorm target only: also generate AIP-160 filter / AIP-132 order_by specs per "+
			"schema plus the shared filterx engine packages (a backend-neutral core and "+
			"gorm + hasura engines); requires go_module")
	gormModule := flags.String("gorm_module", "",
		"repository target only: Go import path of the generated gorm output the "+
			"repository adapters compose (models, stores, filterx)")
	graphqlModule := flags.String("graphql_module", "",
		"repository target only: Go import path of the generated GraphQL client the "+
			"graphql repository adapters compose; empty emits gorm-only repositories")
	graphqlRootFieldPrefix := flags.String("graphql_root_field_prefix", "",
		"repository target only: the DDN subgraph's graphqlRootFieldPrefix (as the graphql "+
			"target's root_field_prefix), carried by the root fields the DDN reference plugin "+
			"config names; empty for an unprefixed subgraph")
	repositoryModule := flags.String("repository_module", "",
		"opensearch target only: Go import path of the generated repository output whose "+
			"projections (store.v1.projection) the OpenSearch indices copy")
	rustCrate := flags.String("crate", "",
		"lang=rust (influxdb, repository targets): the Cargo package name of the output tree, which is one crate "+
			"as gorm's go_module is one Go module (default \"generated\")")
	rustProtoModule := flags.String("rust_proto_module", "",
		"repository target, lang=rust: the Rust module holding the prost messages, as "+
			"protoc-gen-service's Rust target names it (default \"crate::pb\")")
	rustVisibility := flags.String("visibility", "",
		"repository target, lang=rust: the visibility of the generated items, \"pub\" (the default) or "+
			"\"crate\" for pub(crate), so a module mounted privately passes rustc's unreachable_pub")
	references := flags.String("references", "",
		"comma-separated descriptor images (binary FileDescriptorSets, e.g. from "+
			"`buf build <module> -o x.binpb`) read only to discover the targets of "+
			"resource references this run does not generate; added to store.yaml's references:")
	licenseHeader := flags.String("license_header", "",
		"copyright/licence lines to place above the banner of every generated file, "+
			"separated by \\n (e.g. \"Copyright 2026 Me.\\nSPDX-License-Identifier: Apache-2.0\"). "+
			"Write them without comment markers — each target applies its own (\"//\" for Go, "+
			"Prisma and TypeScript, \"--\" for SQL). Unset stamps no copyright, since generated "+
			"code belongs to whoever ran the generator")

	requiredEnumDefault := flags.Bool("required_enum_default", true,
		"false gives no REQUIRED enum column a database default; by default one defaults to its "+
			"first value after *_UNSPECIFIED, so an insert that leaves it out gets that value. "+
			"(store.v1.enum).no_default does the same for one enum")
	indexNames := flags.String("index_names", "",
		"prisma target only: \"declared\" names each index and unique constraint declared with a name "+
			"((entity.v1.table).indexes[].index) by that name (map:); empty keeps Prisma's default names")

	prismaVersion := flags.String("prisma_version", prisma.DefaultVersion,
		"prisma target only: the Prisma release the generated package.json pins, exactly, "+
			"for both prisma and @prisma/client (e.g. 7.10.1)")

	protogen.Options{ParamFunc: flags.Set}.Run(func(p *protogen.Plugin) error {
		// Proto3 `optional` is fully supported (presence is read via field_behavior,
		// not synthetic oneofs); declare it so buf/protoc don't warn.
		p.SupportedFeatures = uint64(pluginpb.CodeGeneratorResponse_FEATURE_PROTO3_OPTIONAL)

		// Set before any target runs: every generated file's banner carries it.
		// protoc passes the opt as one line, so \n in the value is the line break.
		if *licenseHeader != "" {
			provenance.SetLicense(strings.ReplaceAll(*licenseHeader, `\n`, "\n"))
		}
		if err := prisma.SetVersion(*prismaVersion); err != nil {
			return err
		}

		// The graphql target reads a GraphQL endpoint from store.yaml rather than the
		// proto descriptors, so it takes its own path — but still runs as part of a
		// normal plugin invocation and returns files through the protoc response.
		if *target == "graphql" {
			return runGraphQL(p, *config, *goModule, *lang, v)
		}

		// store owns its layout config (protokit has none): load it here and split it
		// across the two seams it feeds — the reader (which needs the telemetry
		// block and the render knobs) and the layout resolver (which owns the
		// database/schema naming policy).
		cfg, err := backend.LoadConfig(*config)
		if err != nil {
			return err
		}

		// Drive the proto build + render through the factory registry. In plugin mode
		// buf selects exactly one target via opt: [target=...] and owns the output dir.
		reader := backend.New(cfg, *goModule, *stores, *telemetry, *converters, *filters).
			WithRepositoryModules(*gormModule, *graphqlModule).
			WithGraphQLRootFieldPrefix(*graphqlRootFieldPrefix).
			WithSearchModules(*repositoryModule).
			WithRustCrate(*rustCrate).
			WithRustProtoModule(*rustProtoModule).
			WithRustVisibility(*rustVisibility).
			WithRequiredEnumDefault(*requiredEnumDefault).
			WithIndexNames(*indexNames)
		if *indexNames != "" && *indexNames != "declared" {
			return fmt.Errorf("index_names=%q: want \"declared\" or empty", *indexNames)
		}
		reg := wire.Registry(
			protokit.Options{Target: *target, Strict: *strict, Version: v, References: referenceImages(cfg, *references)},
			backend.Readers(reader),
			backend.NewLayout(cfg))

		tgt, ok := reg.Targets[*target]
		if !ok {
			if *target == "" {
				return fmt.Errorf("required option \"target\" is missing — add opt: [target=%s] to your buf.gen.yaml plugin entry", reg.TargetNames())
			}
			return fmt.Errorf("unknown target %q — valid targets: %s", *target, reg.TargetNames())
		}

		language, err := wire.Language(tgt, *lang)
		if err != nil {
			return err
		}
		ctx := factory.Ctx{Plugin: p}
		model, err := reg.Sources["proto"].Build(ctx)
		if err != nil {
			return err
		}
		return tgt.Generate(ctx, model, language)
	})
}

// runGraphQL generates the typed GraphQL client during a plugin run. It reads the
// endpoint (or cached schema) and conventions from store.yaml's graphql block,
// introspects, and returns the generated files through the protoc response so buf
// writes them to the plugin entry's out: directory.
func runGraphQL(p *protogen.Plugin, configPath, goModuleOpt, lang, version string) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	if cfg == nil || cfg.GraphQL == nil {
		return fmt.Errorf("target=graphql needs a `graphql:` block in store.yaml (set the config=<path> opt)")
	}
	// Validation only needs the registry's shape (which sources and targets exist),
	// so it is built with no readers and no layout policy.
	validationReg := wire.Registry(protokit.Options{}, nil, nil)
	if err := cfg.Validate(validationReg); err != nil {
		return err
	}
	if _, err := wire.Language(validationReg.Targets["graphql"], lang); err != nil {
		return err
	}

	g := cfg.GraphQL
	dl := dialect.Default()
	if g.Dialect != "" {
		if dl, err = dialect.Get(g.Dialect); err != nil {
			return err
		}
	}
	secret := g.AdminSecret
	if secret != "" {
		if secret, err = config.ResolveSecret(secret); err != nil {
			return err
		}
	}

	entry := cfg.GraphQLEntry()
	goModule := goModuleOpt
	if goModule == "" {
		goModule = entry.GoModule
	}
	if goModule == "" {
		return fmt.Errorf("the graphql target needs go_module (the go_module opt or a generate[].go_module in store.yaml)")
	}
	maxDepth := 1
	if g.MaxDepth != nil {
		maxDepth = *g.MaxDepth
	}

	sink := func(rel string, content []byte) error {
		_, err := p.NewGeneratedFile(rel, "").Write(content)
		return err
	}

	// Construct the graphql source and target through wire so main imports neither
	// same-named graphql package (see wire/graphqlsource.go, graphqltarget.go).
	source := wire.NewGraphQLSource(g.Endpoint, g.Schema, secret, g.Headers, dl, g.RootFieldPrefix, g.TypeNamePrefix)
	target := wire.NewGraphQLTarget(entry.Package, goModule, entry.RuntimeModule, version, maxDepth, parseScalars(g.Scalars), dl, sink)

	model, err := source.Build(factory.Ctx{})
	if err != nil {
		return err
	}
	if err := target.Generate(factory.Ctx{Plugin: p}, model, "go"); err != nil {
		return err
	}
	if entry.DumpSchema && model.RawGraphQL != nil {
		data, err := json.MarshalIndent(model.RawGraphQL, "", "  ")
		if err != nil {
			return err
		}
		return sink(filepath.Join(target.PackageName(), "schema.json"), data)
	}
	return nil
}

// referenceImages merges store.yaml's references: with the references= opt,
// in that order, dropping blanks and repeats.
func referenceImages(cfg *backend.Config, opt string) []string {
	var all []string
	if cfg != nil {
		all = append(all, cfg.References...)
	}
	all = append(all, strings.Split(opt, ",")...)
	var out []string
	seen := map[string]bool{}
	for _, p := range all {
		if p = strings.TrimSpace(p); p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

// parseScalars converts "Name=GoType" entries into a map.
func parseScalars(entries []string) map[string]string {
	out := map[string]string{}
	for _, e := range entries {
		if k, val, ok := strings.Cut(e, "="); ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(val)
		}
	}
	return out
}
