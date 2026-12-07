package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kek-Sec/gopherdrop/internal/models"
	"github.com/kek-Sec/gopherdrop/internal/testutil"
)

func postTextForm(t *testing.T, r *gin.Engine, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/send/text", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestCreateRejectsBlankPassword(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := testutil.DB(t)
	r := gin.New()
	r.POST("/send/text", CreateTextSend(testutil.Config(t), db))

	w := postTextForm(t, r, url.Values{"data": {"secret"}, "password": {"   "}})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 got %d: %s", w.Code, w.Body.String())
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["error"] != "invalid input: password must not be blank" {
		t.Fatalf("unexpected error %q", body["error"])
	}
	var n int
	if err := db.Model(&models.Send{}).Count(&n).Error; err != nil || n != 0 {
		t.Fatalf("no row may exist: n=%d err=%v", n, err)
	}
}

func TestCreateResponseReportsStoredFlags(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := testutil.DB(t)
	r := gin.New()
	r.POST("/send/text", CreateTextSend(testutil.Config(t), db))

	tests := []struct {
		name         string
		form         url.Values
		oneTime      string
		passwordFlag string
	}{
		{"plain", url.Values{"data": {"a"}}, "false", "false"},
		{"password and one-time", url.Values{"data": {"a"}, "password": {" pw "}, "onetime": {"true"}}, "true", "true"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := postTextForm(t, r, tt.form)
			if w.Code != http.StatusOK {
				t.Fatalf("expected 200 got %d: %s", w.Code, w.Body.String())
			}
			var body map[string]string
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body["one_time"] != tt.oneTime || body["password_protected"] != tt.passwordFlag {
				t.Fatalf("unexpected flags: %v", body)
			}
		})
	}
}
