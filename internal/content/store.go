package content

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

const MaxBodyBytes = 1 << 20

var (
	ErrNotFound  = errors.New("article not found")
	ErrDuplicate = errors.New("slug already in use")
	ErrConflict  = errors.New("article revision or version has changed")
	ErrInvalid   = errors.New("invalid article data")
	slugPattern  = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
)

//go:embed schema.sql
var initialSchema string

//go:embed revisions.sql
var revisionSchema string

//go:embed auth.sql
var authSchema string

//go:embed withdrawals.sql
var withdrawalSchema string

type ArticleSummary struct {
	Slug        string
	Title       string
	PublishedAt time.Time
}

type Article struct {
	ArticleSummary
	Body   string
	Blocks []Block
}

type Store struct {
	db *sql.DB
}

func Open(ctx context.Context, path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("SQLite database path is required")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	file := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	file.RawQuery = "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_txlock=immediate"
	db, err := sql.Open("sqlite", file.String())
	if err != nil {
		return nil, err
	}
	if err := migrate(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("open SQLite database: %w", err)
	}
	if err := createOptionalTables(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("open SQLite database: %w", err)
	}
	return &Store{db: db}, nil
}

// createOptionalTables adds tables that do not change the schema version, so
// it runs after the versioned migrations whatever version they end on.
func createOptionalTables(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, categorySchema); err != nil {
		return err
	}
	return tx.Commit()
}

func migrate(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == 0 {
		if _, err := tx.ExecContext(ctx, initialSchema); err != nil {
			return err
		}
		version = 1
	}
	if version == 1 {
		if _, err := tx.ExecContext(ctx, revisionSchema); err != nil {
			return err
		}
		version = 2
	}
	if version == 2 {
		if _, err := tx.ExecContext(ctx, authSchema); err != nil {
			return err
		}
		version = 3
	}
	switch version {
	case 3:
		if _, err := tx.ExecContext(ctx, editorialSchema); err != nil {
			return err
		}
		fallthrough
	case 4:
		if _, err := tx.ExecContext(ctx, withdrawalSchema); err != nil {
			return err
		}
	case 5:
	default:
		return fmt.Errorf("unsupported SQLite schema version %d", version)
	}
	return tx.Commit()
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) CreateDraft(ctx context.Context, slug, title, body string) error {
	return s.Create(ctx, slug, Draft{Title: title, Body: body}, nil)
}

func (s *Store) Create(ctx context.Context, slug string, draft Draft, author *int64) error {
	if len(slug) > 120 || !slugPattern.MatchString(slug) {
		return fmt.Errorf("%w: slug must be 1 to 120 characters using lowercase ASCII letters, digits, and single hyphens between words", ErrInvalid)
	}
	if err := draft.validate(); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `INSERT INTO articles (slug) VALUES (?) ON CONFLICT (slug) DO NOTHING`, slug)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrDuplicate
	}
	id, err := result.LastInsertId()
	if err != nil {
		return err
	}
	if err := appendRevision(ctx, tx, id, draft, author, false); err != nil {
		return err
	}
	return tx.Commit()
}

func validateText(title, body string) (string, error) {
	title = strings.TrimSpace(title)
	if title == "" || !utf8.ValidString(title) || utf8.RuneCountInString(title) > 200 {
		return "", fmt.Errorf("%w: title must contain 1 to 200 UTF-8 characters", ErrInvalid)
	}
	if len(body) > MaxBodyBytes || !utf8.ValidString(body) || strings.TrimSpace(body) == "" {
		return "", fmt.Errorf("%w: body must be UTF-8 text between 1 byte and 1 MiB", ErrInvalid)
	}
	return title, nil
}

func (s *Store) Publish(ctx context.Context, slug string) error {
	return s.publish(ctx, slug, nil, nil)
}

func (s *Store) ListPublished(ctx context.Context) ([]ArticleSummary, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.slug, r.title, a.published_at
		FROM articles a JOIN article_revisions r ON r.id = a.published_revision_id
		WHERE a.published_revision_id IS NOT NULL ORDER BY a.published_at DESC, a.slug`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var articles []ArticleSummary
	for rows.Next() {
		var article ArticleSummary
		var publishedAt int64
		if err := rows.Scan(&article.Slug, &article.Title, &publishedAt); err != nil {
			return nil, err
		}
		article.PublishedAt = time.Unix(publishedAt, 0).UTC()
		articles = append(articles, article)
	}
	return articles, rows.Err()
}

func (s *Store) GetPublished(ctx context.Context, slug string) (Article, error) {
	var article Article
	var publishedAt int64
	var raw *string
	err := s.db.QueryRowContext(ctx, `
		SELECT a.slug, r.title, r.body, a.published_at, r.blocks
		FROM articles a JOIN article_revisions r ON r.id = a.published_revision_id
		WHERE a.slug = ?`, slug).
		Scan(&article.Slug, &article.Title, &article.Body, &publishedAt, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Article{}, ErrNotFound
	}
	if err != nil {
		return Article{}, err
	}
	article.PublishedAt = time.Unix(publishedAt, 0).UTC()
	article.Blocks, err = decodeBlocks(raw)
	return article, err
}
