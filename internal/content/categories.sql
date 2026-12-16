-- Categories are additive. Creating them when missing keeps schema v5
-- readable by executables that do not use categories.
CREATE TABLE IF NOT EXISTS categories (
    id INTEGER PRIMARY KEY,
    slug TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL
);

-- An article belongs to at most one category. The assignment is article
-- metadata, so it never creates a revision or changes the published pointer.
CREATE TABLE IF NOT EXISTS article_categories (
    article_id INTEGER PRIMARY KEY REFERENCES articles (id),
    category_id INTEGER NOT NULL REFERENCES categories (id)
);

CREATE INDEX IF NOT EXISTS article_categories_by_category ON article_categories (category_id, article_id);
