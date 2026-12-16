package content

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

//go:embed categories.sql
var categorySchema string

var ErrCategoryNotFound = errors.New("category not found")

type Category struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

func validateCategory(slug, name string) (string, error) {
	if len(slug) > 120 || !slugPattern.MatchString(slug) {
		return "", fmt.Errorf("%w: category slug must be 1 to 120 characters using lowercase ASCII letters, digits, and single hyphens between words", ErrInvalid)
	}
	name = strings.TrimSpace(name)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 100 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", fmt.Errorf("%w: category name must contain 1 to 100 UTF-8 characters without control characters", ErrInvalid)
	}
	return name, nil
}

func (s *Store) CreateCategory(ctx context.Context, slug, name string) error {
	name, err := validateCategory(slug, name)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `INSERT INTO categories (slug, name) VALUES (?, ?) ON CONFLICT (slug) DO NOTHING`, slug, name)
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
	return nil
}

// RenameCategory changes only the category record. Assigned drafts and
// published revisions stay as they are.
func (s *Store) RenameCategory(ctx context.Context, slug, name string) error {
	name, err := validateCategory(slug, name)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE categories SET name = ? WHERE slug = ?`, name, slug)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrCategoryNotFound
	}
	return nil
}

func (s *Store) ListCategories(ctx context.Context) ([]Category, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT slug, name FROM categories ORDER BY slug`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	categories := []Category{}
	for rows.Next() {
		var category Category
		if err := rows.Scan(&category.Slug, &category.Name); err != nil {
			return nil, err
		}
		categories = append(categories, category)
	}
	return categories, rows.Err()
}

// SetArticleCategory assigns an article to a category, or removes the
// assignment when category is empty. The draft, its lock version and the
// published revision are not changed.
func (s *Store) SetArticleCategory(ctx context.Context, slug, category string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var articleID int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM articles WHERE slug = ?`, slug).Scan(&articleID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if category == "" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM article_categories WHERE article_id = ?`, articleID); err != nil {
			return err
		}
		return tx.Commit()
	}
	var categoryID int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM categories WHERE slug = ?`, category).Scan(&categoryID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrCategoryNotFound
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO article_categories (article_id, category_id) VALUES (?, ?)
		ON CONFLICT (article_id) DO UPDATE SET category_id = excluded.category_id`, articleID, categoryID); err != nil {
		return err
	}
	return tx.Commit()
}

// ListCategoryArticles returns every article assigned to the category with
// its current draft, newest draft revision first, like the editorial list.
func (s *Store) ListCategoryArticles(ctx context.Context, category string) ([]Item, error) {
	var categoryID int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM categories WHERE slug = ?`, category).Scan(&categoryID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrCategoryNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.slug, r.title, r.id, r.created_at, u.username,
			CASE WHEN a.published_revision_id IS NULL THEN 'draft'
			     WHEN a.published_revision_id = r.id THEN 'published'
			     ELSE 'modified' END
		FROM article_categories ac
		JOIN articles a ON a.id = ac.article_id
		JOIN article_revisions r ON r.id = a.draft_revision_id
		LEFT JOIN users u ON u.id = r.author_id
		WHERE ac.category_id = ?
		ORDER BY r.id DESC, a.slug`, categoryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Item{}
	for rows.Next() {
		var item Item
		if err := rows.Scan(&item.Slug, &item.Title, &item.Revision, &item.CreatedAt, &item.Author, &item.State); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
