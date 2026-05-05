package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"example.com/demo/checkout/internal/handler"
	"example.com/demo/checkout/internal/httpx"
	"example.com/demo/checkout/internal/otelinit"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	shutdown, err := otelinit.Setup(ctx, "checkout-svc")
	if err != nil {
		slog.Error("failed to initialize OTel", "error", err)
		os.Exit(1)
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := shutdown(shutdownCtx); err != nil {
			slog.Error("OTel shutdown error", "error", err)
		}
	}()

	// Read feature flag ONCE at startup and store in the Service struct.
	buggyNPlus1 := os.Getenv("BUGGY_NPLUS1") == "true"
	pricingURL := os.Getenv("PRICING_URL")

	slog.Info("checkout-svc starting",
		"pricing_url", pricingURL,
		"buggy_nplus1", buggyNPlus1,
	)

	// Build HTTP client: otelhttp.NewTransport wraps MeteringTransport wraps BaseTransport.
	// This order ensures otelhttp span timing includes the pool wait time.
	transport := otelhttp.NewTransport(
		httpx.NewMeteringTransport(httpx.BaseTransport(), 20),
	)
	client := &http.Client{
		Transport: transport,
		Timeout:   2 * time.Second, // short enough to trigger timeouts under pool exhaustion
	}

	svc := handler.NewService(client, pricingURL, buggyNPlus1)
	mux := http.NewServeMux()
	wrappedMux := svc.RegisterRoutes(mux)

	srv := &http.Server{
		Addr:         ":8080",
		Handler:      wrappedMux,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	go func() {
		slog.Info("checkout-svc listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server error", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down checkout-svc")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("HTTP server shutdown error", "error", err)
	}
}
