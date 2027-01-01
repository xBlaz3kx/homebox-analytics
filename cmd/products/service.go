package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/database"
	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/embeddings"
	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/homebox"
	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/observability"
	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/openfoodfacts"
	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/qdrant"
	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/search"
	"github.com/xBlaz3kx/homebox-analytics/internal/products"
	"github.com/xBlaz3kx/homebox-analytics/internal/products/api"
)

// run wires dependencies, starts the sync loop and HTTP server, and blocks until ctx is cancelled.
func run(ctx context.Context, cfg *Config, version string, baseLogger *zap.Logger) error {
	logger, shutdownTelemetry, err := observability.Setup(ctx, observability.Config{
		Enabled:     cfg.Observability.Enabled,
		ServiceName: cfg.Observability.ServiceName,
		Version:     version,
		Environment: cfg.Observability.Environment,
		Endpoint:    cfg.Observability.Endpoint,
		Protocol:    cfg.Observability.Protocol,
		Insecure:    cfg.Observability.Insecure,
		SampleRatio: cfg.Observability.SampleRatio,
	}, baseLogger)
	if err != nil {
		return fmt.Errorf("setup observability: %w", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := shutdownTelemetry(ctx); err != nil {
			baseLogger.Warn("Telemetry shutdown failed", zap.Error(err))
		}
	}()

	pool, err := database.Connect(ctx, cfg.Postgres.DSN)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := products.Migrate(ctx, pool); err != nil {
		return err
	}

	embedder, err := embeddings.New(embeddings.Config{
		BaseURL:    cfg.Embeddings.BaseURL,
		APIKey:     cfg.Embeddings.APIKey,
		Model:      cfg.Embeddings.Model,
		Dimensions: cfg.Embeddings.Dimensions,
		BatchSize:  cfg.Embeddings.BatchSize,
	})
	if err != nil {
		return err
	}

	dimCtx, cancel := context.WithTimeout(ctx, cfg.Embeddings.Timeout)
	dim, err := embedder.Dimension(dimCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("probe embedding dimension: %w", err)
	}

	index, err := qdrant.New(qdrant.Config{
		Host:       cfg.Qdrant.Host,
		Port:       cfg.Qdrant.Port,
		APIKey:     cfg.Qdrant.APIKey,
		UseTLS:     cfg.Qdrant.UseTLS,
		Collection: cfg.Qdrant.Collection,
	})
	if err != nil {
		return err
	}
	defer func() { _ = index.Close() }()

	err = index.EnsureCollection(ctx, dim, products.KeywordFields)
	switch {
	case errors.Is(err, qdrant.ErrDimensionMismatch):
		return fmt.Errorf("%w (delete the %q collection to reindex with model %q; products are kept in Postgres)", err, cfg.Qdrant.Collection, cfg.Embeddings.Model)
	case err != nil:
		return err
	}

	checks := []api.Check{
		{Name: "postgres", Probe: pool.Ping},
		{Name: "qdrant", Probe: index.Ping},
		{Name: "embeddings", Probe: embedder.Ping},
	}

	var sources []products.Source
	if cfg.Homebox.URL != "" {
		hb, err := homebox.New(homebox.Config{
			URL:      cfg.Homebox.URL,
			APIKey:   cfg.Homebox.APIKey,
			Username: cfg.Homebox.Username,
			Password: cfg.Homebox.Password,
			Timeout:  cfg.Homebox.Timeout,
		})
		if err != nil {
			return err
		}
		sources = append(sources, products.NewHomeboxSource(hb, cfg.Homebox.CodeFields))
		checks = append(checks, api.Check{Name: "homebox", Probe: hb.Ping})
	}

	// Stays a nil interface when disabled, which the service checks for.
	var public products.PublicCatalog
	if off := cfg.OpenFoodFacts; off.Enabled {
		userAgent := "homebox-products/" + version
		if off.Contact != "" {
			userAgent += " (" + off.Contact + ")"
		}
		public, err = openfoodfacts.New(openfoodfacts.Config{BaseURL: off.BaseURL, UserAgent: userAgent, Timeout: off.Timeout})
		if err != nil {
			return err
		}
	}

	svc := products.NewService(products.Config{
		EmbeddingModel: cfg.Embeddings.Model,
		MinSimilarity:  cfg.Matching.MinSimilarity,
		MinMargin:      cfg.Matching.MinMargin,
		Limits:         products.SearchLimits{Default: cfg.Search.DefaultLimit, Max: cfg.Search.MaxLimit},
	}, products.NewPostgresRepository(pool), search.NewHybridSearch(embedder, search.NewEncoder(), index), index, sources, public, logger)
	// Runs before the connections above are closed.
	defer svc.Close()

	gin.SetMode(gin.ReleaseMode)
	server := &http.Server{
		Addr:              cfg.HTTP.Address,
		Handler:           api.NewHandler(svc, checks, logger),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go svc.RunSyncLoop(ctx, cfg.Sync.Interval)

	serverErr := make(chan error, 1)
	go func() {
		logger.Info("HTTP server listening", zap.String("address", cfg.HTTP.Address))
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
		close(serverErr)
	}()

	select {
	case err := <-serverErr:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
	}

	logger.Info("Shutting down")
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), cfg.HTTP.ShutdownTimeout)
	defer cancelShutdown()
	return server.Shutdown(shutdownCtx)
}
