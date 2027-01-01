// Package api exposes the product search service over HTTP using gin.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	"go.uber.org/zap"

	"github.com/xBlaz3kx/homebox-analytics/internal/products"
)

type Products interface {
	Search(ctx context.Context, q products.Query) (products.Result, error)
	Get(ctx context.Context, id string) (*products.Product, error)
	UpsertProducts(ctx context.Context, source string, in []products.Input) error
	DeleteProduct(ctx context.Context, source, externalID string) error
	StartSync(sources []string) error
}

// Check is a named readiness probe.
type Check struct {
	Name  string
	Probe func(ctx context.Context) error
}

type Handler struct {
	products Products
	checks   []Check
	logger   *zap.Logger
}

func NewHandler(p Products, checks []Check, logger *zap.Logger) http.Handler {
	h := &Handler{products: p, checks: checks, logger: logger}

	router := gin.New()
	router.Use(gin.Recovery())
	router.GET("/healthz", func(c *gin.Context) { c.Status(http.StatusOK) })
	router.GET("/readyz", h.ready)

	v1 := router.Group("/api/v1", otelgin.Middleware("homebox-products"))
	v1.GET("/products/search", h.search)
	v1.GET("/products/:id", h.get)
	v1.POST("/sources/:source/products", h.upsertProducts)
	v1.DELETE("/sources/:source/products/:external_id", h.deleteProduct)
	v1.POST("/sync", h.startSync)

	return router
}

func (h *Handler) ready(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()

	status := readyResponse{}
	code := http.StatusOK
	for _, check := range h.checks {
		status[check.Name] = "ok"
		if err := check.Probe(ctx); err != nil {
			status[check.Name] = err.Error()
			code = http.StatusServiceUnavailable
		}
	}
	c.JSON(code, status)
}

func (h *Handler) search(c *gin.Context) {
	var q searchQuery
	// Every other field is free text, so only the limit can be invalid.
	if err := c.ShouldBindQuery(&q); err != nil {
		h.writeError(c, &products.ValidationError{Msg: "limit must be a positive integer"})
		return
	}
	res, err := h.products.Search(c.Request.Context(), q.query())
	h.respond(c, http.StatusOK, res, err)
}

func (h *Handler) get(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		h.writeError(c, &products.ValidationError{Msg: "id must be a UUID"})
		return
	}
	p, err := h.products.Get(c.Request.Context(), id.String())
	h.respond(c, http.StatusOK, p, err)
}

func (h *Handler) upsertProducts(c *gin.Context) {
	var body upsertProductsRequest
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		h.writeError(c, &products.ValidationError{Msg: "invalid JSON body: " + err.Error()})
		return
	}
	err := h.products.UpsertProducts(c.Request.Context(), c.Param("source"), body.Products)
	h.respond(c, http.StatusOK, upsertProductsResponse{Saved: len(body.Products)}, err)
}

func (h *Handler) deleteProduct(c *gin.Context) {
	if err := h.products.DeleteProduct(c.Request.Context(), c.Param("source"), c.Param("external_id")); err != nil {
		h.writeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) startSync(c *gin.Context) {
	var q syncQuery
	if err := c.ShouldBindQuery(&q); err != nil {
		h.writeError(c, &products.ValidationError{Msg: "invalid query: " + err.Error()})
		return
	}
	if err := h.products.StartSync(splitList(q.Sources)); err != nil {
		h.writeError(c, err)
		return
	}
	c.Status(http.StatusAccepted)
}

func (h *Handler) respond(c *gin.Context, status int, body any, err error) {
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(status, body)
}

// writeError maps domain errors to HTTP statuses.
func (h *Handler) writeError(c *gin.Context, err error) {
	status := http.StatusInternalServerError
	var invalid *products.ValidationError
	switch {
	case errors.As(err, &invalid), errors.Is(err, products.ErrEmptyQuery):
		status = http.StatusBadRequest
	case errors.Is(err, products.ErrNotFound):
		status = http.StatusNotFound
	}

	msg := err.Error()
	if status == http.StatusInternalServerError {
		h.logger.Error("Request failed", zap.String("path", c.FullPath()), zap.Error(err))
		msg = "internal error"
	}
	c.JSON(status, errorResponse{Error: msg})
}
