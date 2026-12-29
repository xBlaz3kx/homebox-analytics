package mcp

import (
	"errors"
	"net/http"

	"go.uber.org/zap"

	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/homebox"
	"github.com/xBlaz3kx/homebox-analytics/internal/service/analytics"
	"github.com/xBlaz3kx/homebox-analytics/internal/service/catalog"
	"github.com/xBlaz3kx/homebox-analytics/internal/service/ledger"
)

var errInternal = errors.New("internal error")

type toolErrorer interface {
	toolError(tool string, err error) error
}

// base is shared by both MCP servers.
type base struct {
	logger *zap.Logger
}

// toolError keeps errors the model can act on (invalid input, unknown item, not enough stock,
// Homebox rejecting a request) and hides everything else behind a generic message. The SDK turns
// the returned error into an isError tool result.
func (b *base) toolError(tool string, err error) error {
	var (
		ledgerVE *ledger.ValidationError
		chartVE  *analytics.ValidationError
		inputVE  *inputError
		apiErr   *homebox.APIError
	)
	switch {
	case errors.As(err, &apiErr) && apiErr.StatusCode >= 400 && apiErr.StatusCode < 500 &&
		apiErr.StatusCode != http.StatusUnauthorized && apiErr.StatusCode != http.StatusForbidden:
		return err
	case errors.As(err, &ledgerVE), errors.As(err, &chartVE), errors.As(err, &inputVE),
		errors.Is(err, catalog.ErrEmptyQuery), errors.Is(err, catalog.ErrVendorRequired),
		errors.Is(err, catalog.ErrNotFound), errors.Is(err, ledger.ErrNotFound), errors.Is(err, homebox.ErrNotFound),
		errors.Is(err, ledger.ErrInsufficientQuantity):
		return err
	}
	b.logger.Error("MCP tool failed", zap.String("tool", tool), zap.Error(err))
	return errInternal
}

// inputError marks invalid tool arguments not caught by schema validation.
type inputError struct{ msg string }

func (e *inputError) Error() string { return e.msg }
