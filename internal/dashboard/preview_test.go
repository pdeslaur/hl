package dashboard

import (
	"net/http"
	"os"
	"testing"
	"time"
)

// TestPreview serves the test fixtures on PREVIEW_ADDR until killed, to look
// at the pages in a browser. Skipped unless PREVIEW_ADDR is set.
func TestPreview(t *testing.T) {
	addr := os.Getenv("PREVIEW_ADDR")
	if addr == "" {
		t.Skip("PREVIEW_ADDR isn't set")
	}
	s := &Server{Spec: testSpec(), Reporter: &fakeReporter{}, Actor: &fakeActor{}, Now: func() time.Time { return t0 }}
	h, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}
	t.Fatal(http.ListenAndServe(addr, h))
}
