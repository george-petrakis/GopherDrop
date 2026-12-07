package handlers

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kek-Sec/gopherdrop/internal/models"
	"github.com/kek-Sec/gopherdrop/internal/testutil"
)

func TestHashedPasswordSendOverHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := testutil.DB(t)
	cfg := testutil.Config(t)

	r := gin.New()
	r.POST("/send/text", CreateTextSend(cfg, db))
	r.GET("/send/:id", GetSend(cfg, db))
	r.GET("/send/:id/check", CheckPasswordProtection(db))

	body := url.Values{"data": {testText}, "password": {testPassword}}.Encode()
	req := httptest.NewRequest("POST", "/send/text", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("create expected 200 got %d: %s", w.Code, w.Body.String())
	}

	var row models.Send
	if err := db.First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(row.Password, "$gd-argon2id$") || !strings.HasPrefix(row.Data, "v2:") {
		t.Fatal("stored row should use the argon2id and v2 formats")
	}

	get := func(headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/send/"+row.Hash, nil)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	if w := get(nil); w.Code != http.StatusForbidden {
		t.Fatalf("no password: expected 403 got %d", w.Code)
	}
	if w := get(map[string]string{"X-Send-Password": "wrong"}); w.Code != http.StatusForbidden {
		t.Fatalf("wrong password: expected 403 got %d", w.Code)
	}
	w = get(map[string]string{"X-Send-Password": testPassword})
	if w.Code != http.StatusOK || w.Body.String() != testText {
		t.Fatalf("correct password: expected 200 with the text, got %d %q", w.Code, w.Body.String())
	}

	check := httptest.NewRecorder()
	r.ServeHTTP(check, httptest.NewRequest("GET", "/send/"+row.Hash+"/check", nil))
	if check.Body.String() != `{"requiresPassword":true}` {
		t.Fatalf("unexpected check body %q", check.Body.String())
	}

	// Corrupt the ciphertext: the correct password now yields a server error,
	// never a 403 (which would hide the problem) and never a partial body.
	tampered := []byte(row.Data)
	i := len(tampered) - 6
	if tampered[i] == 'A' {
		tampered[i] = 'B'
	} else {
		tampered[i] = 'A'
	}
	db.Model(&models.Send{}).Where("hash = ?", row.Hash).UpdateColumn("data", string(tampered))

	w = get(map[string]string{"X-Send-Password": testPassword})
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("tampered row: expected 500 got %d", w.Code)
	}
	if strings.Contains(w.Body.String(), testText) {
		t.Fatal("a tampered row must not return content")
	}
}
