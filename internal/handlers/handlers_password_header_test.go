package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kek-Sec/gopherdrop/internal/testutil"
)

func TestGetSendPasswordTransports(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := testutil.DB(t)
	cfg := testutil.Config(t)
	r := gin.New()
	r.POST("/send/text", CreateTextSend(cfg, db))
	r.GET("/send/:id", GetSend(cfg, db))

	const password = "päss wörd+%"
	const wrong = "xxxx-wrong"

	// create returns a fresh send protected by password.
	create := func(t *testing.T) string {
		t.Helper()
		w := postTextForm(t, r, url.Values{"data": {"hello"}, "password": {password}})
		if w.Code != http.StatusOK {
			t.Fatalf("create: expected 200 got %d", w.Code)
		}
		return decodeHash(t, w.Body.Bytes())
	}
	get := func(hash, query string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/send/"+hash+query, nil)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	encoded := url.PathEscape(password)

	tests := []struct {
		name    string
		query   string
		headers map[string]string
		want    int
	}{
		{"encoded header", "", map[string]string{"X-Send-Password-Encoded": encoded}, http.StatusOK},
		{"raw header", "", map[string]string{"X-Send-Password": password}, http.StatusOK},
		{"query", "?password=" + url.QueryEscape(password), nil, http.StatusOK},
		{"encoded beats raw", "", map[string]string{"X-Send-Password-Encoded": encoded, "X-Send-Password": wrong}, http.StatusOK},
		{"raw beats query", "?password=" + wrong, map[string]string{"X-Send-Password": password}, http.StatusOK},
		{"encoded beats query", "?password=" + wrong, map[string]string{"X-Send-Password-Encoded": encoded}, http.StatusOK},
		{"wrong encoded beats right raw", "", map[string]string{"X-Send-Password-Encoded": url.PathEscape(wrong), "X-Send-Password": password}, http.StatusForbidden},
		{"malformed encoding", "", map[string]string{"X-Send-Password-Encoded": "%zz"}, http.StatusBadRequest},
		{"malformed encoding is 400 even with a good raw header", "", map[string]string{"X-Send-Password-Encoded": "%zz", "X-Send-Password": password}, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := get(create(t), tt.query, tt.headers)
			if w.Code != tt.want {
				t.Fatalf("expected %d got %d", tt.want, w.Code)
			}
			if tt.want == http.StatusBadRequest && w.Body.Len() != 0 {
				t.Fatalf("400 must have no body, got %q", w.Body.String())
			}
			if tt.want == http.StatusOK && w.Body.String() != "hello" {
				t.Fatalf("unexpected body %q", w.Body.String())
			}
		})
	}
}

func decodeHash(t *testing.T, body []byte) string {
	t.Helper()
	var resp map[string]string
	if err := json.Unmarshal(body, &resp); err != nil || resp["hash"] == "" {
		t.Fatalf("create response has no hash: %v", err)
	}
	return resp["hash"]
}
