package hubconformance

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

type inviteExpiryTransport http.HandlerFunc

func (handler inviteExpiryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	reply := httptest.NewRecorder()
	http.HandlerFunc(handler).ServeHTTP(reply, req)
	return reply.Result(), nil
}

func TestRedeemAfterInviteExpiry(t *testing.T) {
	for _, tc := range []struct {
		name   string
		hubLag time.Duration
		want   []int
	}{
		{"waits-past-wire-deadline", 0, []int{http.StatusGone}},
		{"retries-pending-redeem", 1500 * time.Millisecond, []int{http.StatusAccepted, http.StatusGone}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				expiresAt := time.Now().Add(2 * time.Second).UTC()
				var firstRedeem time.Time
				var statuses []int
				f := &fixture{origin: "https://hub.example.test", client: &http.Client{
					Transport: inviteExpiryTransport(func(w http.ResponseWriter, req *http.Request) {
						defer req.Body.Close()
						if firstRedeem.IsZero() {
							firstRedeem = time.Now()
						}
						w.Header().Set("Content-Type", "application/json")
						w.Header().Set("Cache-Control", "no-store")
						if time.Now().Before(expiresAt.Add(tc.hubLag)) {
							statuses = append(statuses, http.StatusAccepted)
							w.Header().Set("Retry-After", "5")
							w.WriteHeader(http.StatusAccepted)
							w.Write([]byte(`{"state":"pending_approval"}`))
							return
						}
						statuses = append(statuses, http.StatusGone)
						w.WriteHeader(http.StatusGone)
						w.Write([]byte(`{"error":"invite expired or revoked"}`))
					}),
				}}
				f.redeemAfterInviteExpiry(t, expiresAt, `{}`)
				if firstRedeem.Before(expiresAt.Add(time.Second)) {
					t.Error("first redeem did not wait one second past expires_at")
				}
				if !slices.Equal(statuses, tc.want) {
					t.Fatalf("redeem statuses %v, want %v", statuses, tc.want)
				}
			})
		})
	}
}
