package outbound_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/outbound"
)

func TestDials_CountsEveryConnectionAttempt(t *testing.T) {
	s, _ := server(t, ok)
	c, err := outbound.NewClient(outbound.Config{Policy: netpolicy.OperatorService, Timeout: 5 * time.Second, BodyCap: 16})
	if err != nil {
		t.Fatal(err)
	}
	before := outbound.Dials()

	_, err = do(t, c, http.MethodGet, s.URL, "", nil)

	if err != nil || outbound.Dials() != before+1 {
		t.Errorf("dials went from %d to %d, %v", before, outbound.Dials(), err)
	}
}
