package deezerdl

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestOpenStreamRetries(t *testing.T) {
	old := streamRetryDelays
	streamRetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	t.Cleanup(func() { streamRetryDelays = old })

	for _, tc := range []struct {
		name     string
		statuses []int // um por URL resolvida
		wantOK   bool
	}{
		{"403 passageiro", []int{403, 200}, true},
		{"403 persistente", []int{403, 403, 403}, false},
		{"404 não repete", []int{404}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var i int
				fmt.Sscanf(r.URL.Path, "/%d", &i)
				w.WriteHeader(tc.statuses[i])
			}))
			defer srv.Close()

			resolved := 0
			stream, _, err := openStream(context.Background(), &session{httpClient: srv.Client()}, func() (*media, error) {
				if resolved >= len(tc.statuses) {
					return nil, fmt.Errorf("tentativas demais")
				}
				var m media
				body := fmt.Sprintf(`{"data":[{"media":[{"format":"MP3_320","sources":[{"url":"%s/%d"}]}]}]}`, srv.URL, resolved)
				resolved++
				return &m, json.Unmarshal([]byte(body), &m)
			})
			if stream != nil {
				stream.Close()
			}
			if (err == nil) != tc.wantOK || resolved != len(tc.statuses) {
				t.Fatalf("err=%v, URLs resolvidas=%d, esperava ok=%v com %d", err, resolved, tc.wantOK, len(tc.statuses))
			}
		})
	}
}
