// Package httpx provides HTTP transport utilities with connection pool metering.
package httpx

import (
	"log/slog"
	"net"
	"net/http"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
)

// BaseTransport returns a deliberately small HTTP/1.1 transport to make
// connection pool exhaustion visible under N+1 load.
func BaseTransport() *http.Transport {
	return &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   20,
		MaxConnsPerHost:       20,   // <-- the hard limit that causes the incident
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ForceAttemptHTTP2:     false, // HTTP/1.1 makes per-connection serialization visible
	}
}

// MeteringTransport wraps an inner RoundTripper with a semaphore and OTel metrics
// to track connection pool utilization and surface exhaustion events.
type MeteringTransport struct {
	inner http.RoundTripper
	sem   chan struct{}

	inFlight    metric.Int64UpDownCounter
	queueDepth  metric.Int64UpDownCounter
	acquireWait metric.Float64Histogram
	exhausted   metric.Int64Counter
}

// NewMeteringTransport creates a MeteringTransport that limits concurrency to max
// in-flight requests and records OTel metrics for pool utilization.
func NewMeteringTransport(inner http.RoundTripper, max int) *MeteringTransport {
	m := otel.Meter("checkout-svc/httpx")

	inFlight, _ := m.Int64UpDownCounter("http.client.pool.in_flight",
		metric.WithDescription("Number of in-flight HTTP requests to the pricing service"))
	queueDepth, _ := m.Int64UpDownCounter("http.client.pool.queue_depth",
		metric.WithDescription("Number of requests waiting to acquire a pool slot"))
	acquireWait, _ := m.Float64Histogram("http.client.pool.acquire_wait",
		metric.WithUnit("ms"),
		metric.WithDescription("Time spent waiting to acquire a connection pool slot"),
		metric.WithExplicitBucketBoundaries(1, 5, 10, 25, 50, 100, 250, 500, 1000, 2500))
	exhausted, _ := m.Int64Counter("http.client.pool.exhausted_total",
		metric.WithDescription("Total number of requests abandoned due to pool exhaustion"))

	return &MeteringTransport{
		inner:       inner,
		sem:         make(chan struct{}, max),
		inFlight:    inFlight,
		queueDepth:  queueDepth,
		acquireWait: acquireWait,
		exhausted:   exhausted,
	}
}

// RoundTrip implements http.RoundTripper. It blocks until a semaphore slot is
// available or the request context is cancelled. Pool exhaustion is surfaced
// via metrics and a structured error log.
func (t *MeteringTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	ctx := r.Context()
	start := time.Now()
	t.queueDepth.Add(ctx, +1)

	select {
	case t.sem <- struct{}{}:
		// acquired
	case <-ctx.Done():
		t.queueDepth.Add(ctx, -1)
		t.exhausted.Add(ctx, 1)
		// *** SMOKING GUN log message — agent finds this in Loki ***
		slog.ErrorContext(ctx,
			"pricing pool exhausted: request abandoned waiting for connection",
			"waited_ms", time.Since(start).Milliseconds(),
			"queue_depth_at_giveup", len(t.sem),
			"max_conns", cap(t.sem),
		)
		return nil, ctx.Err()
	}

	waited := time.Since(start)
	t.queueDepth.Add(ctx, -1)
	t.acquireWait.Record(ctx, float64(waited.Milliseconds()))
	t.inFlight.Add(ctx, +1)

	if waited > 250*time.Millisecond {
		slog.WarnContext(ctx, "pricing pool acquire slow",
			"waited_ms", waited.Milliseconds(),
			"queue_depth", len(t.sem))
	}

	defer func() {
		t.inFlight.Add(ctx, -1)
		<-t.sem
	}()

	return t.inner.RoundTrip(r)
}
