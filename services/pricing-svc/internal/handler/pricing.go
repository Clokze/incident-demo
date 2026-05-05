// Package handler provides HTTP handlers for the pricing service.
package handler

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

// Service holds dependencies for HTTP handlers.
type Service struct {
	DB *sql.DB
}

const querySingle = `
    SELECT cents FROM prices
    WHERE sku = $1 AND region = 'eu'
    ORDER BY valid_from DESC
    LIMIT 1
`

const queryBatch = `SELECT sku, cents FROM prices WHERE sku = ANY($1) AND region = 'eu' ORDER BY valid_from DESC`

// RegisterRoutes registers all routes on mux and returns the otelhttp-wrapped handler.
func (s *Service) RegisterRoutes(mux *http.ServeMux) http.Handler {
	mux.HandleFunc("GET /price/{sku}", s.handleGetPrice)
	mux.HandleFunc("POST /prices", s.handleBatchPrices)
	mux.HandleFunc("GET /healthz", handleHealthz)

	return otelhttp.NewHandler(mux, "pricing-svc",
		otelhttp.WithFilter(func(r *http.Request) bool {
			return r.URL.Path != "/healthz"
		}),
	)
}

// handleGetPrice handles GET /price/{sku}.
func (s *Service) handleGetPrice(w http.ResponseWriter, r *http.Request) {
	sku := r.PathValue("sku")
	if sku == "" {
		http.Error(w, "missing sku", http.StatusBadRequest)
		return
	}

	var cents int
	err := s.DB.QueryRowContext(r.Context(), querySingle, sku).Scan(&cents)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		slog.ErrorContext(r.Context(), "query failed", "sku", sku, "error", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]any{
		"sku":   sku,
		"cents": cents,
	}); err != nil {
		slog.ErrorContext(r.Context(), "encode failed", "error", err)
	}
}

// batchRequest is the JSON body for POST /prices.
type batchRequest struct {
	SKUs []string `json:"skus"`
}

// batchResponse is the JSON response for POST /prices.
type batchResponse struct {
	Prices map[string]int `json:"prices"`
}

// handleBatchPrices handles POST /prices.
func (s *Service) handleBatchPrices(w http.ResponseWriter, r *http.Request) {
	var req batchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if len(req.SKUs) == 0 {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(batchResponse{Prices: map[string]int{}})
		return
	}

	// Convert []string to []any for pgx ANY($1) parameter.
	rows, err := s.DB.QueryContext(r.Context(), queryBatch, req.SKUs)
	if err != nil {
		slog.ErrorContext(r.Context(), "batch query failed", "error", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	// Deduplicate: since ORDER BY valid_from DESC, first row per SKU is most recent.
	prices := make(map[string]int, len(req.SKUs))
	for rows.Next() {
		var sku string
		var cents int
		if err := rows.Scan(&sku, &cents); err != nil {
			slog.ErrorContext(r.Context(), "scan failed", "error", err)
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
		// Only record the first (most recent) occurrence per SKU.
		if _, exists := prices[sku]; !exists {
			prices[sku] = cents
		}
	}
	if err := rows.Err(); err != nil {
		slog.ErrorContext(r.Context(), "rows error", "error", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(batchResponse{Prices: prices}); err != nil {
		slog.ErrorContext(r.Context(), "encode failed", "error", err)
	}
}

// handleHealthz handles GET /healthz — returns 204 No Content.
func handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}
