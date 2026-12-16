package content

import (
	"database/sql"
	"path/filepath"
	"testing"
)

type auditEvent struct {
	Revision    int64
	PublishedAt int64
	Actor       sql.NullInt64
}

// TestPublicationAuditEvents checks that each publication records who
// published which revision and when, in the same transaction as the pointer
// change, so a failed audit write leaves the live article unchanged.
func TestPublicationAuditEvents(t *testing.T) {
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
	events := func(slug string) []auditEvent {
		t.Helper()
		rows, err := store.db.QueryContext(ctx, `SELECT e.revision_id, e.published_at, e.actor_id
			FROM publication_events e JOIN articles a ON a.id = e.article_id WHERE a.slug = ? ORDER BY e.id`, slug)
		require(err)
		defer rows.Close()
		var out []auditEvent
		for rows.Next() {
			var event auditEvent
			require(rows.Scan(&event.Revision, &event.PublishedAt, &event.Actor))
			out = append(out, event)
		}
		require(rows.Err())
		return out
	}
	live := func(slug string) (*int64, *int64) {
		t.Helper()
		var revision, at *int64
		require(store.db.QueryRowContext(ctx, `SELECT published_revision_id, published_at FROM articles WHERE slug = ?`, slug).Scan(&revision, &at))
		return revision, at
	}

	const password = "sample password for tests"
	require(store.CreateUser(ctx, "reviewer", "publisher", []byte(password)))
	publisher, session, err := store.Login(ctx, "reviewer", password, "")
	require(err)

	const slug = "audited"
	require(store.CreateDraft(ctx, slug, "First title", "First body"))
	first, err := store.GetHistory(ctx, slug)
	require(err)
	target := Publication{RevisionID: first.DraftRevisionID, LockVersion: first.LockVersion}

	// A failed audit write must roll back the pointer change.
	_, err = store.db.ExecContext(ctx, `CREATE TRIGGER audit_unavailable BEFORE INSERT ON publication_events
		BEGIN SELECT RAISE(ABORT, 'audit store unavailable'); END`)
	require(err)
	if err := store.PublishAs(ctx, slug, target, session); err == nil {
		t.Fatal("publication succeeded although its audit event could not be written")
	}
	if revision, at := live(slug); revision != nil || at != nil {
		t.Fatalf("failed audit write left the draft published: revision=%v at=%v", revision, at)
	}
	if got := events(slug); len(got) != 0 {
		t.Fatalf("failed publication recorded events: %+v", got)
	}
	_, err = store.db.ExecContext(ctx, `DROP TRIGGER audit_unavailable`)
	require(err)

	// The same request succeeds once the audit store works again.
	require(store.PublishAs(ctx, slug, target, session))
	revision, at := live(slug)
	got := events(slug)
	if len(got) != 1 || revision == nil || at == nil {
		t.Fatalf("want one event after publishing, got %+v (live revision %v)", got, revision)
	}
	if got[0].Revision != first.DraftRevisionID || got[0].PublishedAt != *at ||
		!got[0].Actor.Valid || got[0].Actor.Int64 != publisher.ID {
		t.Fatalf("event %+v does not match revision %d, time %d and actor %d", got[0], first.DraftRevisionID, *at, publisher.ID)
	}

	// Retrying the applied publication adds no second event.
	require(store.PublishAs(ctx, slug, target, session))
	if again := events(slug); len(again) != 1 || again[0] != got[0] {
		t.Fatalf("retry changed the audit trail: %+v", again)
	}

	// With a newer draft, a failed audit write keeps the old revision live.
	require(store.SaveDraft(ctx, slug, "Second title", "Second body", first.LockVersion))
	second, err := store.GetHistory(ctx, slug)
	require(err)
	_, err = store.db.ExecContext(ctx, `CREATE TRIGGER audit_unavailable BEFORE INSERT ON publication_events
		BEGIN SELECT RAISE(ABORT, 'audit store unavailable'); END`)
	require(err)
	next := Publication{RevisionID: second.DraftRevisionID, LockVersion: second.LockVersion}
	if err := store.PublishAs(ctx, slug, next, session); err == nil {
		t.Fatal("publication of the new draft succeeded although its audit event could not be written")
	}
	if nowRevision, nowAt := live(slug); *nowRevision != first.DraftRevisionID || *nowAt != *at {
		t.Fatalf("failed audit write replaced the live revision: revision=%d at=%d", *nowRevision, *nowAt)
	}
	article, err := store.GetPublished(ctx, slug)
	require(err)
	if article.Title != "First title" {
		t.Fatalf("live title after failed publication = %q", article.Title)
	}
	_, err = store.db.ExecContext(ctx, `DROP TRIGGER audit_unavailable`)
	require(err)

	// The local CLI path records the event without an account.
	require(store.Publish(ctx, slug))
	got = events(slug)
	if len(got) != 2 || got[1].Revision != second.DraftRevisionID || got[1].Actor.Valid {
		t.Fatalf("unexpected events after CLI publication: %+v", got)
	}
}
