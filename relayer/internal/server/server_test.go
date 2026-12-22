package server

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
)

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	return addr
}

func TestEndpoints(t *testing.T) {
	reg := prometheus.NewRegistry()
	reg.MustRegister(prometheus.NewCounter(prometheus.CounterOpts{Name: "tessera_test_total", Help: "x"}))
	var notReady atomic.Bool
	notReady.Store(true)
	addr := freeAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		errc <- Run(ctx, addr, reg, func() error {
			if notReady.Load() {
				return errors.New("sepolia index has not synced")
			}
			return nil
		})
	}()

	get := func(method, path string) (int, string, http.Header) {
		t.Helper()
		var resp *http.Response
		require.Eventually(t, func() bool {
			req, _ := http.NewRequest(method, "http://"+addr+path, nil)
			var err error
			resp, err = http.DefaultClient.Do(req)
			return err == nil
		}, 5*time.Second, 10*time.Millisecond)
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return resp.StatusCode, string(b), resp.Header
	}

	code, body, h := get("GET", "/healthz")
	require.Equal(t, 200, code)
	require.Equal(t, "ok\n", body)
	require.Equal(t, "nosniff", h.Get("X-Content-Type-Options"))
	require.Equal(t, "text/plain; charset=utf-8", h.Get("Content-Type"))

	code, body, _ = get("GET", "/readyz")
	require.Equal(t, 503, code)
	require.Contains(t, body, "sepolia")
	notReady.Store(false)
	code, _, _ = get("GET", "/readyz")
	require.Equal(t, 200, code)

	code, body, h = get("GET", "/metrics")
	require.Equal(t, 200, code)
	require.True(t, strings.Contains(body, "tessera_test_total"))
	require.Equal(t, "nosniff", h.Get("X-Content-Type-Options"))

	code, _, _ = get("POST", "/healthz")
	require.Equal(t, http.StatusMethodNotAllowed, code)
	code, _, _ = get("GET", "/admin")
	require.Equal(t, http.StatusNotFound, code)

	cancel()
	require.NoError(t, <-errc, "graceful shutdown")
}

func TestRunFailsWhenTheAddressIsTaken(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()
	err = Run(context.Background(), ln.Addr().String(), prometheus.NewRegistry(), func() error { return nil })
	require.Error(t, err)
}
