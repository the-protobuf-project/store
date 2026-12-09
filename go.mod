module github.com/the-protobuf-project/store

go 1.26.4

require (
	buf.build/gen/go/the-protobuf-project/store/grpc/go v1.6.2-20261201054222-f763559c418c.1
	buf.build/gen/go/the-protobuf-project/store/protocolbuffers/go v1.36.12-20261201054222-f763559c418c.2
	github.com/the-protobuf-project/protokit v1.4.5-0.20261209052414-d81cedebe8e0
	google.golang.org/genproto/googleapis/api v0.0.0-20261110000943-09e21b237f2c
	google.golang.org/grpc v1.85.0
	google.golang.org/protobuf v1.36.12
	gopkg.in/yaml.v3 v3.0.1
	gorm.io/driver/postgres v1.6.3
	gorm.io/gorm v1.31.2
)

require (
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/pgx/v5 v5.11.0 // indirect
	github.com/jackc/puddle/v2 v2.2.3 // indirect
	github.com/jinzhu/inflection v1.0.0 // indirect
	github.com/jinzhu/now v1.1.5 // indirect
	github.com/kr/pretty v0.3.1 // indirect
	github.com/rogpeppe/go-internal v1.14.1 // indirect
	golang.org/x/net v0.62.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20261110000943-09e21b237f2c // indirect
)

// plugin/entity was a nested module until 4a0752d, and the proxy still serves
// its old pseudo-version, which provides plugin/entity/pb/entitypbv1 as this
// module does. v0.1.0 is its tombstone: a release with no packages. Requiring
// it lifts every consumer past the old pseudo-version, so that import is never
// ambiguous (#92).
require github.com/the-protobuf-project/store/plugin/entity v0.1.0

require (
	github.com/agnivade/levenshtein v1.2.2 // indirect
	github.com/bufbuild/protocompile v0.14.1 // indirect
	github.com/the-protobuf-project/telemetry/telemetry-go v1.4.0
	github.com/vektah/gqlparser/v2 v2.5.64
	golang.org/x/sync v0.25.0 // indirect
)
