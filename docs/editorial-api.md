# Editorial API

Provision users locally with `user create -username USER -role ROLE` and a UTF-8 password on stdin. The accepted roles are `editor`, `publisher`, and `administrator`. Use a non-echoing terminal prompt or a protected secret input. For example, in Bash:

```sh
read -r -s -p 'Password: ' cms_password
printf '\n'
printf '%s\n' "$cms_password" | CMS -db cms.db user create -username reporter -role editor
unset cms_password
```

Replace `CMS` with the executable for this repository. Start `CMS -db cms.db serve` and open `/admin/` on the same origin. Use `user disable -username USER` to disable an account and revoke its active sessions.

## Session and roles

Mutations require an `Origin` header matching the configured origin. Local loopback serving accepts the corresponding loopback or localhost origin by default. For browsers connecting through an HTTPS reverse proxy, pass `serve -origin https://cms.example.com` using the actual browser origin. Omit the trailing slash. The proxy must terminate TLS.

Successful login sets an HttpOnly, SameSite=Strict cookie scoped to the API for up to 12 hours. An HTTPS origin adds the Secure flag. Each server process allows five failed or pending sign-ins per source IP in a one-minute window. A successful sign-in releases only its own slot. A full window returns 429 with `Retry-After: 60`. A busy password verifier returns 429 with `Retry-After: 1` without consuming an attempt. Behind a reverse proxy, clients share the proxy connection address. Forwarded headers do not change this address. API responses containing session or draft data use `Cache-Control: no-store`.

Editor, Publisher and Administrator can create, read and edit shared drafts. Only Publisher and Administrator can publish or unpublish through HTTP. The local publication CLI runs with the operator's filesystem privileges.

## Endpoints

Send `Content-Type: application/json` for requests with a body. Article endpoints use the article slug as their path identifier.

| Method and path | JSON request | Success |
| --- | --- | --- |
| POST `/api/v1/auth/login` | `username`, `password` | 200 with account and session cookie |
| GET `/api/v1/auth/me` | | 200 with current account |
| POST `/api/v1/auth/logout` | | 204 with session cookie expired |
| GET `/api/v1/articles` | query parameters `q`, `state`, `page` | 200 with `items` and `total` |
| GET `/api/v1/articles/{slug}/preview/{id}` | | 200 with private HTML for the selected saved revision |
| POST `/api/v1/articles` | `slug`, `title`, `body`, optional `blocks` | 201 with article slug |
| GET `/api/v1/articles/{slug}` | | 200 with article revision history and draft/public revision IDs |
| GET `/api/v1/articles/{slug}/revisions` | | 200 with the same revision history |
| PUT `/api/v1/articles/{slug}/draft` | `title`, `body`, `version`, optional `blocks` | 204 |
| POST `/api/v1/articles/{slug}/publish` | `revision`, `version` | 204 |
| POST `/api/v1/articles/{slug}/unpublish` | Live `revision`, current `version` | 204 |
| PUT `/api/v1/articles/{slug}/category` | `category` slug, or `null` to remove | 204 |
| GET `/api/v1/categories` | | 200 with `items` |
| POST `/api/v1/categories` | `slug`, `name` | 201 with category slug |
| PUT `/api/v1/categories/{slug}` | `name` | 204 |
| GET `/api/v1/categories/{slug}/articles` | | 200 with `items` |

Save and publish requests use the `lock_version` from the history as `version`. Publish also requires the reviewed `draft_revision_id` as `revision`. Unauthorized sessions receive 401, insufficient permissions or an invalid origin receive 403, and an obsolete version or revision receives 409. Repeating an already applied publish with the same version and revision returns 204 and retains its original publication event.

To unpublish, send the current `published_revision_id` as `revision` and the current `lock_version` as `version`. This removes the live page and listing, preserves the newest draft and advances the lock version. An immediate retry returns 204 without another event. A changed live revision or a later edit returns 409. Reload the history before publishing again.

## Browsing and editing

The list shows ten articles per page, newest draft revision first. The first page is 1. `q` matches literal title text after trimming the query. SQLite folds ASCII case. Non-ASCII case and accents must match. Omit `state` for all articles, or pass `draft` (not currently public), `modified` (unpublished edits) or `published` (no pending edits). Listing and preview require a session and return `Cache-Control: no-store`. The preview ID must belong to the requested slug.

To create or edit rich text, send `blocks` alongside a plain `body`. Each block is a paragraph, heading or bullet. Consecutive bullets form one list. Joining run text within each block and separating blocks with a newline must reproduce `body` exactly. A run can include `bold` and an absolute HTTP or HTTPS `href`. The server rejects unknown block types, unsupported links and mismatched text. The renderer escapes article text. A request without blocks saves a plain text revision.

```json
{
  "slug": "field-notes",
  "title": "Field notes",
  "body": "Morning\nRead more",
  "blocks": [
    {"kind": "heading", "runs": [{"text": "Morning"}]},
    {"kind": "paragraph", "runs": [{"text": "Read more", "bold": true, "href": "https://example.org/"}]}
  ]
}
```

The admin interface offers a reload when a save or publication is stale. Copy unsaved edits before reloading. The confirmation sends the exact revision ID and version from the reviewed draft. To reuse an earlier revision, open its preview and choose **Restore as draft**. The editor submits the original title, body and blocks with the current lock version to the draft endpoint. This creates a revision under the signed-in account and leaves the published revision unchanged. Save pending edits first. If another user has saved a newer draft, reload it before deciding whether to restore.

## Categories

Any signed-in account can create, rename and assign categories. A category slug uses the same rules as an article slug, and its name has 1 to 100 characters. An article belongs to at most one category. Assigning another category replaces the previous one, and `null` removes it. The article history includes the current `category` slug, or `null`.

A category is article metadata, not part of a revision. Creating, renaming or assigning a category does not create a revision, change `lock_version` or publish a draft. `GET /api/v1/categories/{slug}/articles` lists the assigned articles in the same item format and order as the article list, including unpublished drafts. Unknown articles and categories return 404. Categories are not shown on the public site.

## Comparing saved revisions

Open **Compare revisions** in the history panel. Choose two saved revisions or swap their order. By default the draft is compared with the published revision when they differ, otherwise with its predecessor. The comparison highlights title, paragraph, formatting and link changes. Unsaved edits are excluded. This view does not write to the server.

For an article with more than 1,000 blocks or plain-text lines, both versions appear as full text to bound the cost of matching paragraphs.

## Database compatibility

Back up existing SQLite data and try the upgraded executable on a copy first. The `categories` and `article_categories` tables are created when missing and do not change the schema version. Schema v5 adds `article_withdrawals` to record the withdrawn live revision, account, previous lock version and time in the same transaction. Schema v4 adds the author and structured content to each new web revision. Existing accounts, sessions, publication records and plain text remain readable. Older revisions and local CLI writes have no attributed account. Restore the original backup before running an older executable.
