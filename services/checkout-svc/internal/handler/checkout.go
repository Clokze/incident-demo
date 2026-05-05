// Package handler provides HTTP handlers for the checkout service.
package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

// Cart is the JSON body for POST /checkout.
type Cart struct {
	Lines []struct {
		SKU string `json:"sku"`
		Qty int    `json:"qty"`
	} `json:"lines"`
}

// Service holds dependencies for the checkout HTTP handlers.
type Service struct {
	httpClient       *http.Client
	pricingURL       string
	buggyNPlus1      bool
	tracer           trace.Tracer
	ordersTotal      metric.Int64Counter
	checkoutDuration metric.Float64Histogram
}

// NewService constructs a Service with OTel instruments initialized.
func NewService(client *http.Client, pricingURL string, buggyNPlus1 bool) *Service {
	m := otel.Meter("checkout-svc")

	ordersTotal, _ := m.Int64Counter("orders_total",
		metric.WithDescription("Total number of checkout orders processed"))
	checkoutDuration, _ := m.Float64Histogram("checkout_duration",
		metric.WithUnit("ms"),
		metric.WithDescription("End-to-end checkout duration, tagged by pricing call path"),
		metric.WithExplicitBucketBoundaries(5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000))

	return &Service{
		httpClient:       client,
		pricingURL:       pricingURL,
		buggyNPlus1:      buggyNPlus1,
		tracer:           otel.Tracer("checkout-svc"),
		ordersTotal:      ordersTotal,
		checkoutDuration: checkoutDuration,
	}
}

// RegisterRoutes registers all checkout routes on mux and returns the otelhttp-wrapped handler.
func (s *Service) RegisterRoutes(mux *http.ServeMux) http.Handler {
	mux.HandleFunc("POST /checkout", s.handleCheckout)
	mux.HandleFunc("GET /healthz", handleHealthz)

	return otelhttp.NewHandler(mux, "checkout-svc",
		otelhttp.WithFilter(func(r *http.Request) bool {
			return r.URL.Path != "/healthz"
		}),
	)
}

// handleCheckout handles POST /checkout.
func (s *Service) handleCheckout(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	start := time.Now()

	var cart Cart
	if err := json.NewDecoder(r.Body).Decode(&cart); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if len(cart.Lines) == 0 {
		http.Error(w, "cart is empty", http.StatusBadRequest)
		return
	}

	var (
		prices map[string]int
		err    error
		path   string
	)

	if s.buggyNPlus1 {
		path = "nplus1"
		prices, err = s.fetchPricesNPlus1(ctx, cart)
	} else {
		path = "batch"
		prices, err = s.fetchPricesBatch(ctx, cart)
	}

	elapsed := time.Since(start).Milliseconds()
	s.checkoutDuration.Record(ctx, float64(elapsed), metric.WithAttributes(
		attribute.String("path", path),
	))

	if err != nil {
		slog.ErrorContext(ctx, "failed to fetch prices", "error", err, "path", path)
		http.Error(w, "failed to fetch prices from pricing service", http.StatusBadGateway)
		return
	}

	// Compute line totals.
	type lineResult struct {
		SKU   string `json:"sku"`
		Qty   int    `json:"qty"`
		Cents int    `json:"cents"`
		Total int    `json:"total"`
	}
	lines := make([]lineResult, 0, len(cart.Lines))
	total := 0
	for _, l := range cart.Lines {
		cents := prices[l.SKU]
		lineTotal := cents * l.Qty
		total += lineTotal
		lines = append(lines, lineResult{
			SKU:   l.SKU,
			Qty:   l.Qty,
			Cents: cents,
			Total: lineTotal,
		})
	}

	s.ordersTotal.Add(ctx, 1, metric.WithAttributes(
		attribute.String("status", "ok"),
	))

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if err := json.NewEncoder(w).Encode(map[string]any{
		"lines":       lines,
		"total_cents": total,
	}); err != nil {
		slog.ErrorContext(ctx, "encode response failed", "error", err)
	}
}

// priceResponse matches GET /price/{sku} response.
type priceResponse struct {
	SKU   string `json:"sku"`
	Cents int    `json:"cents"`
}

// fetchPrice performs a single GET /price/{sku} call (used in N+1 mode).
func (s *Service) fetchPrice(ctx context.Context, sku string) (int, error) {
	ctx, span := s.tracer.Start(ctx, "fetchPrice")
	defer span.End()

	url := fmt.Sprintf("%s/price/%s", s.pricingURL, sku)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, fmt.Errorf("build request: %w", err)
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("GET %s: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return 0, nil // SKU not in this region — treat as zero price
	}
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("pricing-svc returned %d for sku %s", resp.StatusCode, sku)
	}

	var pr priceResponse
	if err := json.NewDecoder(resp.Body).Decode(&pr); err != nil {
		return 0, fmt.Errorf("decode price response: %w", err)
	}
	return pr.Cents, nil
}

// fetchPricesNPlus1 calls pricing-svc once per SKU — the buggy N+1 pattern.
func (s *Service) fetchPricesNPlus1(ctx context.Context, cart Cart) (map[string]int, error) {
	ctx, span := s.tracer.Start(ctx, "fetchPricesNPlus1")
	defer span.End()

	prices := make(map[string]int, len(cart.Lines))
	for _, line := range cart.Lines {
		if _, seen := prices[line.SKU]; seen {
			continue
		}
		cents, err := s.fetchPrice(ctx, line.SKU)
		if err != nil {
			return nil, fmt.Errorf("fetch price for %s: %w", line.SKU, err)
		}
		prices[line.SKU] = cents
	}
	return prices, nil
}

// batchPriceRequest matches POST /prices request body.
type batchPriceRequest struct {
	SKUs []string `json:"skus"`
}

// batchPriceResponse matches POST /prices response body.
type batchPriceResponse struct {
	Prices map[string]int `json:"prices"`
}

// fetchPricesBatch calls pricing-svc once with all SKUs — the efficient path.
func (s *Service) fetchPricesBatch(ctx context.Context, cart Cart) (map[string]int, error) {
	ctx, span := s.tracer.Start(ctx, "fetchPricesBatch")
	defer span.End()

	// Deduplicate SKUs before sending.
	seen := make(map[string]struct{}, len(cart.Lines))
	skus := make([]string, 0, len(cart.Lines))
	for _, l := range cart.Lines {
		if _, ok := seen[l.SKU]; !ok {
			seen[l.SKU] = struct{}{}
			skus = append(skus, l.SKU)
		}
	}

	body, err := json.Marshal(batchPriceRequest{SKUs: skus})
	if err != nil {
		return nil, fmt.Errorf("marshal batch request: %w", err)
	}

	url := fmt.Sprintf("%s/prices", s.pricingURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build batch request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("POST %s: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("pricing-svc batch returned %d", resp.StatusCode)
	}

	var bpr batchPriceResponse
	if err := json.NewDecoder(resp.Body).Decode(&bpr); err != nil {
		return nil, fmt.Errorf("decode batch price response: %w", err)
	}
	return bpr.Prices, nil
}

// handleHealthz handles GET /healthz — returns 204 No Content.
func handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}
