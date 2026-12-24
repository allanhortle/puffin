package daemon

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNotFromPages(t *testing.T) {
	h := notFromPages(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	for name, c := range map[string]struct {
		header, value string
		want          int
	}{
		"Companion":            {"", "", http.StatusNoContent},
		"node's fetch":         {"Sec-Fetch-Mode", "cors", http.StatusNoContent},
		"typed in by hand":     {"Sec-Fetch-Site", "none", http.StatusNoContent},
		"another site":         {"Sec-Fetch-Site", "cross-site", http.StatusForbidden},
		"another port here":    {"Sec-Fetch-Site", "same-site", http.StatusForbidden},
		"a name pointed at us": {"Sec-Fetch-Site", "same-origin", http.StatusForbidden},
		"a post":               {"Origin", "https://example.com", http.StatusForbidden},
	} {
		r := httptest.NewRequest(http.MethodGet, "/sweep", nil)
		if c.header != "" {
			r.Header.Set(c.header, c.value)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%s: %d, want %d", name, w.Code, c.want)
		}
	}
}
