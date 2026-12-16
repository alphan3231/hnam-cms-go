package content

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestCategoryAssignmentAndListing(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "cms.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	require := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	slugs := func(items []Item) []string {
		out := []string{}
		for _, item := range items {
			out = append(out, item.Slug+":"+item.State)
		}
		return out
	}

	require(store.CreateCategory(ctx, "travel", "  Du lịch  "))
	require(store.CreateCategory(ctx, "food", "Food"))
	if err := store.CreateCategory(ctx, "travel", "Again"); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate category returned %v", err)
	}
	for _, bad := range [][2]string{{"Travel", "Travel"}, {"", "Empty"}, {"ok", " "}, {"ok", "line\nbreak"}} {
		if err := store.CreateCategory(ctx, bad[0], bad[1]); !errors.Is(err, ErrInvalid) {
			t.Fatalf("CreateCategory(%q, %q) returned %v", bad[0], bad[1], err)
		}
	}
	categories, err := store.ListCategories(ctx)
	require(err)
	if len(categories) != 2 || categories[0] != (Category{"food", "Food"}) || categories[1] != (Category{"travel", "Du lịch"}) {
		t.Fatalf("unexpected categories: %+v", categories)
	}

	require(store.CreateDraft(ctx, "hanoi", "Hà Nội", "Draft body"))
	require(store.CreateDraft(ctx, "saigon", "Sài Gòn", "Live body"))
	require(store.Publish(ctx, "saigon"))
	require(store.CreateDraft(ctx, "pho", "Phở", "Soup"))

	require(store.SetArticleCategory(ctx, "hanoi", "travel"))
	require(store.SetArticleCategory(ctx, "saigon", "travel"))
	require(store.SetArticleCategory(ctx, "pho", "travel"))
	// Moving an article replaces its previous category.
	require(store.SetArticleCategory(ctx, "pho", "food"))
	if err := store.SetArticleCategory(ctx, "missing", "travel"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown article returned %v", err)
	}
	if err := store.SetArticleCategory(ctx, "hanoi", "missing"); !errors.Is(err, ErrCategoryNotFound) {
		t.Fatalf("unknown category returned %v", err)
	}

	travel, err := store.ListCategoryArticles(ctx, "travel")
	require(err)
	if got := slugs(travel); len(got) != 2 || got[0] != "saigon:published" || got[1] != "hanoi:draft" {
		t.Fatalf("unexpected travel articles: %v", got)
	}
	food, err := store.ListCategoryArticles(ctx, "food")
	require(err)
	if got := slugs(food); len(got) != 1 || got[0] != "pho:draft" {
		t.Fatalf("unexpected food articles: %v", got)
	}
	if _, err := store.ListCategoryArticles(ctx, "missing"); !errors.Is(err, ErrCategoryNotFound) {
		t.Fatalf("unknown category listing returned %v", err)
	}

	history, err := store.GetHistory(ctx, "pho")
	require(err)
	if history.Category == nil || *history.Category != "food" {
		t.Fatalf("history category = %v, want food", history.Category)
	}
	require(store.SetArticleCategory(ctx, "pho", ""))
	history, err = store.GetHistory(ctx, "pho")
	require(err)
	if history.Category != nil {
		t.Fatalf("history category after removal = %q", *history.Category)
	}
	food, err = store.ListCategoryArticles(ctx, "food")
	require(err)
	if len(food) != 0 {
		t.Fatalf("removed assignment still listed: %v", slugs(food))
	}
}

func TestCategoryEditsDoNotPublishDrafts(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "cms.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	require := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	require(store.CreateCategory(ctx, "news", "News"))
	require(store.CreateDraft(ctx, "draft-only", "Draft only", "Not public"))
	require(store.CreateDraft(ctx, "edited", "Live title", "Live body"))
	require(store.Publish(ctx, "edited"))
	live, err := store.GetHistory(ctx, "edited")
	require(err)
	require(store.SaveDraft(ctx, "edited", "Pending title", "Pending body", live.LockVersion))

	before := map[string]History{}
	for _, slug := range []string{"draft-only", "edited"} {
		history, err := store.GetHistory(ctx, slug)
		require(err)
		before[slug] = history
		require(store.SetArticleCategory(ctx, slug, "news"))
	}
	require(store.RenameCategory(ctx, "news", "Latest news"))
	if err := store.RenameCategory(ctx, "missing", "Name"); !errors.Is(err, ErrCategoryNotFound) {
		t.Fatalf("renaming an unknown category returned %v", err)
	}

	for slug, old := range before {
		now, err := store.GetHistory(ctx, slug)
		require(err)
		samePublished := (old.PublishedRevisionID == nil) == (now.PublishedRevisionID == nil) &&
			(old.PublishedRevisionID == nil || *old.PublishedRevisionID == *now.PublishedRevisionID)
		if now.LockVersion != old.LockVersion || now.DraftRevisionID != old.DraftRevisionID ||
			!samePublished || len(now.Revisions) != len(old.Revisions) {
			t.Fatalf("category edits changed %s: before %+v, after %+v", slug, old, now)
		}
	}
	if _, err := store.GetPublished(ctx, "draft-only"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("draft became public after category edits: %v", err)
	}
	article, err := store.GetPublished(ctx, "edited")
	require(err)
	if article.Title != "Live title" || article.Body != "Live body" {
		t.Fatalf("pending draft became public after category edits: %+v", article)
	}
	categories, err := store.ListCategories(ctx)
	require(err)
	if len(categories) != 1 || categories[0].Name != "Latest news" {
		t.Fatalf("rename not stored: %+v", categories)
	}
	// The stale lock version still saves, so the assignment did not invalidate
	// an editor's open draft.
	require(store.SaveDraft(ctx, "edited", "Next title", "Next body", before["edited"].LockVersion))
}

func TestCategoryTablesKeepSchemaVersion(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "cms.db")
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateCategory(ctx, "kept", "Kept"); err != nil {
		t.Fatal(err)
	}
	var version int
	if err := store.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 5 {
		t.Fatalf("user_version = %d, want 5", version)
	}
	store.Close()
	reopened, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	categories, err := reopened.ListCategories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(categories) != 1 || categories[0].Slug != "kept" {
		t.Fatalf("categories lost on reopen: %+v", categories)
	}
}
