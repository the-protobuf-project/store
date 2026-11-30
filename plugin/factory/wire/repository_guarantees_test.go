// Copyright 2026 The Protobuf Project authors.
// SPDX-License-Identifier: Apache-2.0

package wire_test

// repository_guarantees_test.go checks properties of the generated repository
// layer that a byte comparison accepts silently when a template change drops
// them: that every etag guard reads its row FOR UPDATE -- repox.IfMatch's on a
// delete included -- that every resource is
// batchable, and that a value object a filter can reach has a GraphQL lookup.
// The goldens pin the bytes; these pin what the bytes must keep doing.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// repositoryGoldens are the cases whose goldens hold a repository package.
var repositoryGoldens = []string{
	"testdata/cases/repository/golden/repository/v1/orgv1",
	"testdata/cases/deepgraph/golden/repository/v1/deepv1",
	"testdata/cases/datetimezone/golden/repository/v1/dtzv1",
	"testdata/cases/versionedpkg/golden/repository/v1/resourcev1",
	"testdata/cases/references/golden/repository/catalog/catalog",
	"testdata/cases/references/golden/repository/lending/lending",
}

func readGolden(t *testing.T, dir, file string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// funcBody returns the body of the function whose signature line starts with
// sig, up to the closing brace at column zero.
func funcBody(src, sig string) (string, bool) {
	i := strings.Index(src, sig)
	if i < 0 {
		return "", false
	}
	j := strings.Index(src[i:], "\n}\n")
	if j < 0 {
		return "", false
	}
	return src[i : i+j], true
}

// Two writers holding one etag must not both pass the guard: the row is read
// FOR UPDATE before the etag is compared, so the second waits for the first
// and then sees the etag it wrote.
func TestGormEtagGuardsLockTheRow(t *testing.T) {
	guard := regexp.MustCompile(`func \(r \*Gorm(\w+)Repository\) (updateTx|updateOutputOnlyTx)\(`)
	for _, dir := range repositoryGoldens {
		src := readGolden(t, dir, "gorm.go")
		found := guard.FindAllString(src, -1)
		if len(found) == 0 {
			t.Fatalf("%s: no guarded writes found", dir)
		}
		for _, sig := range found {
			body, _ := funcBody(src, sig)
			lock := strings.Index(body, `clause.Locking{Strength: "UPDATE"}`)
			if lock < 0 {
				t.Errorf("%s: %s reads its row without FOR UPDATE", dir, sig)
				continue
			}
			if cmp := strings.Index(body, "repox.ErrConflict"); cmp >= 0 && cmp < lock {
				t.Errorf("%s: %s compares the etag before locking the row", dir, sig)
			}
		}
	}
}

// Every resource -- value objects and deep graphs included -- can be queued
// in a Batch, and every Batch can share a Unit with other schemas'.
func TestEveryResourceIsBatchable(t *testing.T) {
	model := regexp.MustCompile(`(?m)^type (\w+)Repository interface`)
	for _, dir := range repositoryGoldens {
		src := readGolden(t, dir, "repository.go")
		if !strings.Contains(src, "func NewBatchIn(u *repox.Unit, opts ...Option) Batch") {
			t.Errorf("%s: no NewBatchIn", dir)
		}
		batch, ok := funcBody(src, "type Batch interface {")
		if !ok {
			t.Fatalf("%s: no Batch interface", dir)
		}
		for _, m := range model.FindAllStringSubmatch(src, -1) {
			for _, method := range []string{"Create" + m[1] + "(", "Update" + m[1] + "(m *", "Delete" + m[1] + "(name string)"} {
				if !strings.Contains(batch, method) {
					t.Errorf("%s: Batch lacks %s", dir, method)
				}
			}
		}
	}
}

// A GraphQL batch update guarded by an etag asserts it inside the request:
// the post-checked self-update is queued before the pre-checked write.
func TestGraphQLBatchGuardIsInTheRequest(t *testing.T) {
	src := readGolden(t, "testdata/cases/repository/golden/repository/v1/orgv1", "graphql.go")
	body, ok := funcBody(src, "func (r *GraphQLOrganisationRepository) updateOps(")
	if !ok {
		t.Fatal("no updateOps")
	}
	post, pre := strings.Index(body, ".PostCheck("), strings.Index(body, ".PreCheck(")
	if post < 0 || pre < 0 || post > pre {
		t.Fatalf("want the post-checked assertion queued before the pre-checked update:\n%s", body)
	}
}

// External references are resolved on every write path, on both backends:
// the repositories (through guard) and every Batch create or update. A purge
// on either backend goes through the keep-if-referenced path, and both map a
// foreign-key violation onto repox.ErrForeignKey.
func TestReferenceIntegrityOnEveryPath(t *testing.T) {
	const dir = "testdata/cases/references/golden/repository/lending/lending"
	repo := readGolden(t, dir, "repository.go")
	for _, sig := range []string{
		"func (g *guardedLoanRepository) Create(",
		"func (g *guardedLoanRepository) Update(",
		"func (g *guardedLoanRepository) UpdateWithOutputOnly(",
	} {
		body, ok := funcBody(repo, sig)
		if !ok || !strings.Contains(body, "resolveLoanReferences(") {
			t.Errorf("%s does not resolve references", sig)
		}
	}
	if body, ok := funcBody(repo, "func (g *guardedLoanRepository) Delete("); !ok || !strings.Contains(body, "CheckDelete(") {
		t.Error("Delete does not consult referrers")
	}
	for _, file := range []string{"gorm.go", "graphql.go"} {
		src := readGolden(t, dir, file)
		recv := map[string]string{"gorm.go": "gormBatch", "graphql.go": "graphQLBatch"}[file]
		for _, m := range []string{"CreateLoan(", "UpdateLoan(", "UpdateLoanWithOutputOnly("} {
			body, ok := funcBody(src, "func (b *"+recv+") "+m)
			if !ok || !strings.Contains(body, "queueLoanReferences(") {
				t.Errorf("%s: batch %s does not resolve references", file, m)
			}
		}
		if body, ok := funcBody(src, "func (b *"+recv+") PurgeLoan("); !ok || !strings.Contains(body, "queueLoanPurge(") {
			t.Errorf("%s: batch purge does not ask referrers", file)
		}
		if !strings.Contains(src, "PurgeExpired(ctx context.Context, now time.Time)") {
			t.Errorf("%s: no PurgeExpired", file)
		}
	}
	gql := readGolden(t, dir, "graphql.go")
	if !strings.Contains(gql, `"violates foreign key constraint"`) {
		t.Error("graphql.go does not map foreign key violations")
	}
}

// A nested resource's id is unique only under its parent, so no generated
// path may find its row by the last name segment: on GORM every read and
// write is keyed by the name column, on GraphQL the row is found by name
// first (find/rowID), and a Batch resolves it the same way.
func TestNestedResourcesAreKeyedByName(t *testing.T) {
	const dir = "testdata/cases/references/golden/repository/catalog/catalog"
	byLast := "ids[len(ids)-1]"
	gormSrc := readGolden(t, dir, "gorm.go")
	gqlSrc := readGolden(t, dir, "graphql.go")
	for _, model := range []string{"Book", "Page"} {
		for _, m := range []string{"Get", "rowKey", "Update", "UpdateWithOutputOnly", "UpdateOutputOnly", "updateOutputOnlyTx", "Delete", "Undelete", "Purge", "PurgeExpired"} {
			body, ok := funcBody(gormSrc, "func (r *Gorm"+model+"Repository) "+m+"(")
			if ok && strings.Contains(body, byLast) {
				t.Errorf("Gorm%sRepository.%s keys by the last name segment", model, m)
			}
		}
		for _, m := range []string{"get", "updateTx", "markDeleted", "purge"} {
			body, ok := funcBody(gormSrc, "func (r *Gorm"+model+"Repository) "+m+"(")
			if ok && strings.Contains(body, `"id = ?`) {
				t.Errorf("Gorm%sRepository.%s finds its row by id", model, m)
			}
		}
		for _, m := range []string{"Get", "rowID", "update", "UpdateOutputOnly", "Delete", "Undelete", "Purge", "PurgeExpired"} {
			body, ok := funcBody(gqlSrc, "func (r *GraphQL"+model+"Repository) "+m+"(")
			if ok && strings.Contains(body, byLast) {
				t.Errorf("GraphQL%sRepository.%s keys by the last name segment", model, m)
			}
		}
		for _, m := range []string{"Update" + model + "(", "Delete" + model + "(", "Purge" + model + "("} {
			for _, src := range []string{gormSrc, gqlSrc} {
				for _, recv := range []string{"func (b *gormBatch) ", "func (b *graphQLBatch) "} {
					if body, ok := funcBody(src, recv+m); ok && strings.Contains(body, byLast) {
						t.Errorf("%s%s keys by the last name segment", recv, m)
					}
				}
			}
		}
	}
	// A page's book column and List scope go through the book's name.
	if body, _ := funcBody(gormSrc, "func (r *GormPageRepository) linkParents("); !strings.Contains(body, "repox.RowKey(") {
		t.Error("GormPageRepository does not resolve its book by name")
	}
	// The book's lookup lives in its schema's parent file, the one file that
	// imports the book's client package.
	parentSrc := readGolden(t, dir, "graphql_parent_catalog.go")
	if body, _ := funcBody(gqlSrc, "func (r *GraphQLPageRepository) linkParents("); !strings.Contains(body, "catalogBooksKey(ctx, r.Svc, n)") {
		t.Error("GraphQLPageRepository does not resolve its book by name")
	}
	if body, _ := funcBody(parentSrc, "func catalogBooksKey("); !strings.Contains(body, "booksql.Name.Eq(name)") {
		t.Error("catalogBooksKey does not find the book by its name")
	}
	if body, _ := funcBody(gqlSrc, "func (r *GraphQLPageRepository) parentScope("); !strings.Contains(body, "pagesql.BookId.In(") {
		t.Error("GraphQLPageRepository.List does not scope by the book rows found by name")
	}
}

// A "-" in a parent widens only its own segment: under "shelves/s/books/-"
// a page List matches the pages' own names, so it stays under shelf s, on
// both adapters; only a parent of nothing but "-" reads every parent.
func TestWildcardParentKeepsNamedSegments(t *testing.T) {
	dir := "testdata/cases/references/golden/repository/catalog/catalog"
	for file, sig := range map[string]string{
		"gorm.go":    "func (r *GormPageRepository) parentScope(",
		"graphql.go": "func (r *GraphQLPageRepository) parentScope(",
	} {
		body, ok := funcBody(readGolden(t, dir, file), sig)
		if !ok {
			t.Fatalf("%s: no %s", file, sig)
		}
		if !strings.Contains(body, "repox.AllWild(parentIDs)") || !strings.Contains(body, `parent + "/pages/-"`) {
			t.Errorf("%s: %s reads across every parent for a partial wildcard", file, sig)
		}
	}
}

// A repeated reference kept in a join table is written with its record --
// in the create's transaction, and on an update the mask names -- and read
// back on every read, on both adapters.
func TestJoinFieldsArePersisted(t *testing.T) {
	dir := "testdata/cases/references/golden/repository/catalog/catalog"
	gormSrc, gqlSrc := readGolden(t, dir, "gorm.go"), readGolden(t, dir, "graphql.go")
	for _, c := range []struct{ src, sig, want string }{
		{gormSrc, "func (r *GormShelfRepository) insertTx(", "shelfFeaturedJoin.Write(ctx, tx, id, in.GetFeatured())"},
		{gormSrc, "func (r *GormShelfRepository) updateTx(", `repox.InMask(paths, "featured")`},
		{gormSrc, "func (r *GormShelfRepository) toProto(", `out.Featured = joined["featured"]`},
		{gormSrc, "func (r *GormShelfRepository) list(", "r.readJoins(ctx, r.DB, in.ReadMask, keys...)"},
		{gqlSrc, "func (r *GraphQLShelfRepository) Create(", "r.shelfFeaturedJoinOps(ctx, &ops, ci.Id, in.GetFeatured(), false)"},
		{gqlSrc, "func (r *GraphQLShelfRepository) update(", "r.writeJoins(ctx, id, merged, paths)"},
		{gqlSrc, "func (r *GraphQLShelfRepository) toProto(", `out.Featured = joined["featured"]`},
		{gqlSrc, "func (r *GraphQLShelfRepository) insertOps(", "r.shelfFeaturedJoinOps(ctx, gtx, ci.Id, in.GetFeatured(), false)"},
		{gqlSrc, "func (r *GraphQLShelfRepository) updateOps(", "r.shelfFeaturedJoinOps(ctx, &atx, id, merged.GetFeatured(), true)"},
	} {
		body, ok := funcBody(c.src, c.sig)
		if !ok {
			t.Errorf("no %s", c.sig)
			continue
		}
		if !strings.Contains(body, c.want) {
			t.Errorf("%s does not %s", c.sig, c.want)
		}
	}
}

// A delete guarded by repox.IfMatch applies the etag in the write itself, on
// both backends: a soft delete's and an undelete's guarded statement carries
// it, a hard delete reads its row FOR UPDATE (GORM) or sends it as the
// delete's preCheck (GraphQL). Checking first and writing after would let a
// write between the two slip past.
func TestIfMatchGuardsTheWrite(t *testing.T) {
	const dir = "testdata/cases/references/golden/repository/catalog/catalog"
	gormSrc, gqlSrc := readGolden(t, dir, "gorm.go"), readGolden(t, dir, "graphql.go")
	for sig, wants := range map[string][]string{
		"func (r *GormBookRepository) Delete(":      {"etag := repox.IfMatchOf(ctx)", "r.markDeleted(ctx, r.DB, key, etag)"},
		"func (r *GormBookRepository) markDeleted(": {`q = q.Where("etag = ?", etag)`, "return q.Updates("},
		"func (r *GormBookRepository) Undelete(":    {"etag := repox.IfMatchOf(ctx)", `q = q.Where("etag = ?", etag)`, "res := q.Updates("},
	} {
		body, ok := funcBody(gormSrc, sig)
		for _, want := range wants {
			if !ok || !strings.Contains(body, want) {
				t.Errorf("%s lacks %q", sig, want)
			}
		}
	}
	for _, sig := range []string{"func (r *GraphQLBookRepository) Delete(", "func (r *GraphQLBookRepository) Undelete("} {
		body, ok := funcBody(gqlSrc, sig)
		guard, write := strings.Index(body, "match = graphql.And(match, "), strings.Index(body, "UpdateIfMatch(ctx, id, ")
		if !ok || guard < 0 || write < 0 || guard > write || !strings.Contains(body[write:], ", match)") {
			t.Errorf("%s does not send the etag in its guarded write:\n%s", sig, body)
		}
	}

	hardGorm, hardGQL := 0, 0
	for _, d := range repositoryGoldens {
		src := readGolden(t, d, "gorm.go")
		for _, m := range regexp.MustCompile(`func \(r \*Gorm(\w+)Repository\) ifMatch\(`).FindAllStringSubmatch(src, -1) {
			hardGorm++
			body, _ := funcBody(src, m[0])
			lock, cmp := strings.Index(body, `clause.Locking{Strength: "UPDATE"}`), strings.Index(body, "!= etag")
			if lock < 0 || cmp < 0 || lock > cmp {
				t.Errorf("%s: %s ifMatch compares the etag without locking the row", d, m[1])
			}
		}
		b, err := os.ReadFile(filepath.Join(d, "graphql.go"))
		if os.IsNotExist(err) {
			continue // a case generated without a GraphQL backend
		}
		gql := string(b)
		for _, m := range regexp.MustCompile(`func \(r \*GraphQL(\w+)Repository\) remove\(`).FindAllStringSubmatch(gql, -1) {
			body, _ := funcBody(gql, m[0])
			if !strings.Contains(body, "repox.IfMatchOf(ctx)") {
				continue
			}
			hardGQL++
			if !strings.Contains(body, ".Delete().PreCheck(") || !strings.Contains(body, "Delete(ctx, id, req...)") {
				t.Errorf("%s: %s remove checks the etag outside the delete", d, m[1])
			}
		}
	}
	if hardGorm == 0 || hardGQL == 0 {
		t.Fatalf("no hard delete guarded by an etag in the goldens (gorm %d, graphql %d): the check checks nothing", hardGorm, hardGQL)
	}
}

// An update reads its row with its value objects preloaded, and GORM's Save
// upserts a loaded association and copies its id back into the foreign key,
// over the one the update just set. Every association the update preloads
// is cleared before the row is saved.
func TestGormUpdateDetachesPreloads(t *testing.T) {
	update := regexp.MustCompile(`func \(r \*Gorm(\w+)Repository\) updateTx\(`)
	preload := regexp.MustCompile(`\.Preload\("(\w+)"`)
	for _, dir := range repositoryGoldens {
		src := readGolden(t, dir, "gorm.go")
		for _, sig := range update.FindAllString(src, -1) {
			body, _ := funcBody(src, sig)
			save := strings.Index(body, "r.store(tx).Update(ctx, &existing)")
			if save < 0 {
				continue
			}
			for _, m := range preload.FindAllStringSubmatch(body, -1) {
				if !strings.Contains(body[:save], "existing."+m[1]+" = nil") {
					t.Errorf("%s: %s saves the row with %s still attached", dir, sig, m[1])
				}
			}
		}
	}
}
