package inventory

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
)

func TestRetainedAncestryBlocksHiddenPendingChildButNotShallowCopy(t *testing.T) {
	f, _ := retainedMutationFixture(t, false)
	ctx := context.Background()
	inside, err := f.client.File.Create().SetName("nested").SetType(int(types.FileTypeFolder)).
		SetOwner(f.owner).SetParent(f.destination).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.client.File.UpdateOneID(f.source.ID).SetParent(inside).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	guard, err := PrepareRetainedAncestry(ctx, f.files)
	if err != nil || !guard.Enabled() {
		t.Fatalf("retained guard was not enabled: %v", err)
	}
	fc, tx, txCtx := retainedMutationTx(t, f)
	check := func(maximum int, root RetainedAncestryRoot) error {
		return guard.Check(txCtx, fc, tx, f.owner.ID, maximum, root)
	}
	// The outer app selection carries only a folder from before SQL Tx;
	// detection must use current child/metadata/entity DB rows.
	if err := check(99, RetainedAncestryRoot{File: f.destination}); !errors.Is(err, ErrReloadRetainedEntity) {
		t.Fatalf("operation on an ancestor ignored nested pending upload: %v", err)
	}
	if err := check(1, RetainedAncestryRoot{File: f.destination, Shallow: true}); err != nil {
		t.Fatalf("true Depth:0 directory copy must not visit descendants: %v", err)
	}
	if err := check(1, RetainedAncestryRoot{File: f.destination}); !errors.Is(err, ErrRetainedAncestryBoundary) {
		t.Fatalf("recursive walk continued after exhausting proof budget: %v", err)
	}
	stale := *f.destination
	stale.Name = "earlier-path"
	if err := check(99, RetainedAncestryRoot{File: &stale, Shallow: true}); !errors.Is(err, ErrRetainedAncestryBoundary) {
		t.Fatalf("pre-lock path identity accepted after a rename: %v", err)
	}
	if err := guard.Check(ctx, fc, tx, f.owner.ID, 99, RetainedAncestryRoot{File: f.destination}); !errors.Is(err, ErrRetainedAncestryBoundary) {
		t.Fatalf("transaction from another context was accepted: %v", err)
	}
}

func TestRetainedAncestryAllowsCommittedCopyAndRejectsEarlierPlaceholder(t *testing.T) {
	f, _ := retainedMutationFixture(t, true, true)
	ctx := context.Background()
	source := f.snapshot(t)
	guard, err := PrepareRetainedAncestry(ctx, f.files)
	if err != nil || !guard.Enabled() {
		t.Fatalf("retained guard was not enabled: %v", err)
	}
	fc, tx, txCtx := retainedMutationTx(t, f)
	roots := []RetainedAncestryRoot{{File: source}, {File: f.destination, Shallow: true}}
	// Include in-context composed routes: only the real outer tx owns
	// the storage lock and its tx-scoped Ent client.
	childFC, childTx, childCtx, err := WithTx(txCtx, f.files)
	if err != nil {
		t.Fatal(err)
	}
	if err := guard.Check(childCtx, childFC, childTx, f.owner.ID, 99, roots...); err != nil {
		t.Fatalf("ordinary copy of a completed retained upload refused: %v", err)
	}
	stale := *source
	stale.Edges.Metadata = []*ent.Metadata{{Name: "sys:upload_session_id", Value: "ac5237a1-0ab0-8bc0-a000-000000001122"}}
	if err := guard.Check(txCtx, fc, tx, f.owner.ID, 99, RetainedAncestryRoot{File: &stale}); !errors.Is(err, ErrReloadRetainedEntity) {
		t.Fatalf("old first-layer copy model can leak v8 metadata: %v", err)
	}
	if _, _, err := fc.Copy(txCtx, []*ent.File{source}, map[int][]*ent.File{source.FileChildren: {f.destination}}); err != nil {
		t.Fatalf("failed committed stock copy after exact guard: %v", err)
	}
	if err := Commit(tx); err != nil {
		t.Fatal(err)
	}
}

func TestRetainedAncestryLegacyNoSchemaDoesNotRequireWriter(t *testing.T) {
	f := entityLiveFixture(t)
	ctx := context.Background()
	guard, err := PrepareRetainedAncestry(ctx, f.files)
	if err != nil || guard.Enabled() {
		t.Fatalf("stock schema unexpectedly requires retained ancestry: %v", err)
	}
	if err := guard.Check(ctx, f.files, nil, f.owner.ID, 1, RetainedAncestryRoot{File: f.source}); err != nil {
		t.Fatalf("legacy path gained a transaction requirement: %v", err)
	}
}

func TestRetainedAncestrySQLiteChildPlanIgnoresLargeUnrelatedSameOwnerTree(t *testing.T) {
	f, _ := retainedMutationFixture(t, false)
	ctx := context.Background()
	unrelated, err := f.client.File.Create().SetName("unrelated-large").SetType(int(types.FileTypeFolder)).
		SetOwner(f.owner).SetParentID(f.source.FileChildren).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := f.client.File.Create().SetName("ordinary-leaf").SetType(int(types.FileTypeFile)).
		SetOwner(f.owner).SetParent(f.destination).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Cardinality is deliberately much larger than the selected tree and
	// its small configured proof budget. All files share the same owner.
	const unrelatedFiles = 50000
	result, err := f.client.ExecContext(ctx, `WITH RECURSIVE nums(n) AS (
			SELECT 1 UNION ALL SELECT n+1 FROM nums WHERE n<?)
			INSERT INTO files(created_at,updated_at,type,name,file_children,owner_id)
			SELECT CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,?,printf('unrelated-%06d',n),?,? FROM nums`,
		unrelatedFiles, int(types.FileTypeFile), unrelated.ID, f.owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	if inserted, err := result.RowsAffected(); err != nil || inserted != unrelatedFiles {
		t.Fatalf("large fixture was not written: %d %v", inserted, err)
	}
	if err := f.client.File.UpdateOneID(f.source.ID).SetParent(unrelated).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.client.ExecContext(ctx, "ANALYZE"); err != nil {
		t.Fatal(err)
	}
	guard, err := PrepareRetainedAncestry(ctx, f.files)
	if err != nil || !guard.Enabled() {
		t.Fatalf("retained guard was not enabled: %v", err)
	}
	fc, tx, txCtx := retainedMutationTx(t, f)
	rows, err := fc.GetClient().QueryContext(txCtx, "EXPLAIN QUERY PLAN "+retainedAncestrySQLiteChildSQL(2), f.destination.ID, leaf.ID, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, aux int
		var detail string
		if err := rows.Scan(&id, &parent, &aux, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
		if strings.HasPrefix(detail, "SCAN ") || strings.Contains(detail, "USE TEMP B-TREE") {
			t.Fatalf("query walked unrelated rows or sorted outside the parent index: %v", plan)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if joined := strings.Join(plan, "\n"); !strings.Contains(joined, "SEARCH c USING INDEX "+retainedAncestrySQLiteChildIndex) ||
		!strings.Contains(joined, "SEARCH nested USING COVERING INDEX "+retainedAncestrySQLiteChildIndex) {
		t.Fatalf("both child and leaf probes must use the parent index: %v", plan)
	}
	selected := RetainedAncestryRoot{File: f.destination}
	if err := guard.Check(txCtx, fc, tx, f.owner.ID, 2, selected); err != nil {
		t.Fatalf("unrelated retained tree consumed the selected tree budget: %v", err)
	}
	if err := fc.GetClient().File.UpdateOneID(f.source.ID).SetParent(leaf).Exec(txCtx); err != nil {
		t.Fatal(err)
	}
	// Malformed older rows may put children under a non-folder. The leaf
	// fast path must still inspect actual nested edges in the mutation Tx.
	if err := guard.Check(txCtx, fc, tx, f.owner.ID, 3, selected); !errors.Is(err, ErrReloadRetainedEntity) {
		t.Fatalf("file type disguised a current retained descendant: %v", err)
	}
}
