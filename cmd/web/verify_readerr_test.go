package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/henry190927/trading-bot/bingx"
)

// An exchange that answers nothing must not render "all protected & matched".
// The positions read failing used to return an empty orphan list, which with
// an empty journal is exactly the input that lights the green badge — the page
// claimed a clean account having read nothing (UX audit 2026-12-01, A1).
func TestVerifyUnreadableExchangeIsNotGreen(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("JOURNAL_PATH", filepath.Join(dir, "journal.csv"))
	gin.SetMode(gin.TestMode)
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "stub", http.StatusServiceUnavailable)
	}))
	t.Cleanup(stub.Close)
	client := &bingx.Client{APIKey: "k", APISecret: "s", Host: stub.URL, HTTP: stub.Client(), DryRun: true}

	dicts, _ := loadDicts(i18nFS)
	pages, err := parsePages(assets, dicts)
	if err != nil {
		t.Fatal(err)
	}
	s := &server{dicts: dicts, pages: pages, client: client}
	r := gin.New()
	r.GET("/ops/verify", s.handleVerifyExchange)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), "GET", "/ops/verify", nil))
	out := w.Body.String()

	if !strings.Contains(out, "</html>") {
		t.Fatalf("page truncated: %d %s", w.Code, tail(out, 300))
	}
	if strings.Contains(out, `ui-pill ok`) {
		t.Error("green all-ok badge rendered although the exchange could not be read")
	}
	if !strings.Contains(out, s.dicts["zh"]["verify.readErr"]) || !strings.Contains(out, s.dicts["zh"]["verify.orphansUnread"]) {
		t.Error("no read-error banner / orphan 'unread' line")
	}
}
