// Copyright 2026 The Protobuf Project authors.
// SPDX-License-Identifier: Apache-2.0

package references_test

// valueobject_test.go checks that an update keeps a resource's value object:
// replacing it stores the new one, and updating another field leaves it be.
// The row is read with the value object preloaded, and GORM's Save writes a
// loaded association back, so an update that left it attached pointed the
// row at the replaced value object, which it then deleted.

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/the-protobuf-project/store/examples/generated/go/protobuf/references/catalogv1"
)

func TestUpdateKeepsValueObject(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	s, err := w.cat.Genres.Create(ctx, &catalogv1.Genre{DisplayName: "fiction", Location: &catalogv1.Location{Room: "east", Bay: 1}})
	if err != nil {
		t.Fatal(err)
	}

	want := &catalogv1.Location{Room: "west", Bay: 2}
	s.Location = want
	got, err := w.cat.Genres.Update(ctx, s, []string{"location"})
	if err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(got.GetLocation(), want) {
		t.Fatalf("after replacing it: location %v, want %v", got.GetLocation(), want)
	}

	got.DisplayName = "fantasy"
	got, err = w.cat.Genres.Update(ctx, got, []string{"display_name"})
	if err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(got.GetLocation(), want) {
		t.Fatalf("after another field: location %v, want %v", got.GetLocation(), want)
	}
	if read, err := w.cat.Genres.Get(ctx, s.GetName()); err != nil || !proto.Equal(read.GetLocation(), want) {
		t.Fatalf("read back: %v %v, want %v", read.GetLocation(), err, want)
	}
}
