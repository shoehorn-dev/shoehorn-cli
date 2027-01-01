package api

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A request that went out and got no whole answer may have done what it asked for. One that never
// left did nothing, whatever stopped it.
func TestUnanswered(t *testing.T) {
	serve := func(handler http.HandlerFunc) string {
		server := httptest.NewServer(handler)
		t.Cleanup(server.Close)
		return server.URL
	}
	hangUp := func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }
	secure := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(secure.Close)
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	// Takes the connection and never says a word of TLS.
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = silent.Close() })

	for name, tc := range map[string]struct {
		server string
		want   bool
	}{
		"the server hung up": {serve(hangUp), true},
		"the answer broke off": {serve(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100")
			_, _ = io.WriteString(w, `{"id":`)
		}), true},
		"no answer in time": {serve(func(_ http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			<-r.Context().Done()
		}), true},
		"an answer":                    {serve(http.NotFound), false},
		"nobody listens":               {closed.URL, false},
		"a certificate it can't trust": {secure.URL, false},
		"no TLS handshake in time":     {"https://" + silent.Addr().String(), false},
		"a scheme it can't speak":      {"ftp://127.0.0.1", false},
		"a host that isn't there":      {"http://shoehorn.invalid", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			err := NewClient(tc.server).Post(ctx, "/x", map[string]string{"a": "b"}, nil)
			if err == nil {
				t.Fatal("no error")
			}
			var unanswered *UnansweredError
			if got := errors.As(err, &unanswered); got != tc.want {
				t.Errorf("unanswered = %v, want %v: %v", got, tc.want, err)
			}
		})
	}
}

// The mark changes neither the words of an error nor what is under it.
func TestUnanswered_KeepsTheError(t *testing.T) {
	cause := io.ErrUnexpectedEOF
	err := error(&UnansweredError{Err: cause})
	if err.Error() != cause.Error() || !errors.Is(err, cause) || !isRetryable(err) {
		t.Errorf("got %q, which isn't %q any more", err, cause)
	}
}
