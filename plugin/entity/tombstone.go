//go:build entitytombstone

package entity

// No build sets the entitytombstone tag. go mod tidy reads every file
// whatever its tags, so this import keeps the root module's require of the
// retired plugin/entity module's tombstone release (go.mod, #92). Without the
// require, a consumer's build list can keep that module's old pseudo-version,
// which also provides pb/entitypbv1, and the import is ambiguous.
import _ "github.com/the-protobuf-project/store/plugin/entity/tombstone"
