package admin

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"hnamcms/internal/content"
	"hnamcms/internal/site"
)

func TestCategoryEndpoints(t *testing.T) {
	ctx := t.Context()
	store, err := content.Open(ctx, filepath.Join(t.TempDir(), "cms.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	const origin = "https://cms.example.test"
	const password = "sample password for tests"
	handler, err := New(store, site.New(store), origin, &net.TCPAddr{})
	if err != nil {
		t.Fatal(err)
	}
	send := func(method, path, body string, session *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		if session != nil {
			r.AddCookie(session)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s returned %d instead of %d: %s", method, path, w.Code, status, w.Body)
		}
		return w
	}
	if err := store.CreateUser(ctx, "staff", "editor", []byte(password)); err != nil {
		t.Fatal(err)
	}
	editor := send("POST", "/api/v1/auth/login", `{"username":"staff","password":"`+password+`"}`, nil, 200).Result().Cookies()[0]

	send("GET", "/api/v1/categories", "", nil, 401)
	send("POST", "/api/v1/categories", `{"slug":"travel","name":"Travel"}`, nil, 401)
	send("POST", "/api/v1/categories", `{"slug":"travel","name":"Travel"}`, editor, 201)
	send("POST", "/api/v1/categories", `{"slug":"travel","name":"Again"}`, editor, 409)
	send("POST", "/api/v1/categories", `{"slug":"Bad Slug","name":"Bad"}`, editor, 400)
	send("PUT", "/api/v1/categories/travel", `{"name":"Du lịch"}`, editor, 204)
	send("PUT", "/api/v1/categories/missing", `{"name":"Missing"}`, editor, 404)

	var listed struct{ Items []content.Category }
	if err := json.Unmarshal(send("GET", "/api/v1/categories", "", editor, 200).Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Items) != 1 || listed.Items[0] != (content.Category{Slug: "travel", Name: "Du lịch"}) {
		t.Fatalf("unexpected categories: %+v", listed.Items)
	}

	send("POST", "/api/v1/articles", `{"slug":"hanoi","title":"Hà Nội","body":"Draft"}`, editor, 201)
	send("PUT", "/api/v1/articles/hanoi/category", `{"category":"travel"}`, nil, 401)
	send("PUT", "/api/v1/articles/hanoi/category", `{"category":"missing"}`, editor, 404)
	send("PUT", "/api/v1/articles/missing/category", `{"category":"travel"}`, editor, 404)
	send("PUT", "/api/v1/articles/hanoi/category", `{"category":"travel"}`, editor, 204)
	send("GET", "/articles/hanoi", "", nil, 404)

	var history content.History
	if err := json.Unmarshal(send("GET", "/api/v1/articles/hanoi", "", editor, 200).Body.Bytes(), &history); err != nil {
		t.Fatal(err)
	}
	if history.Category == nil || *history.Category != "travel" || history.PublishedRevisionID != nil {
		t.Fatalf("unexpected history after assignment: %+v", history)
	}
	var articles struct{ Items []content.Item }
	if err := json.Unmarshal(send("GET", "/api/v1/categories/travel/articles", "", editor, 200).Body.Bytes(), &articles); err != nil {
		t.Fatal(err)
	}
	if len(articles.Items) != 1 || articles.Items[0].Slug != "hanoi" || articles.Items[0].State != "draft" {
		t.Fatalf("unexpected category articles: %+v", articles.Items)
	}
	send("GET", "/api/v1/categories/missing/articles", "", editor, 404)

	send("PUT", "/api/v1/articles/hanoi/category", `{"category":null}`, editor, 204)
	if err := json.Unmarshal(send("GET", "/api/v1/categories/travel/articles", "", editor, 200).Body.Bytes(), &articles); err != nil {
		t.Fatal(err)
	}
	if len(articles.Items) != 0 {
		t.Fatalf("removed assignment still listed: %+v", articles.Items)
	}
}
