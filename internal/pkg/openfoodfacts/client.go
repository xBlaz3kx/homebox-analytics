// Package openfoodfacts looks up products by barcode in Open Food Facts and its sister databases
// for cosmetics, pet food and other products.
package openfoodfacts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/time/rate"
)

const (
	// apiVersion is pinned because the response schema changes between minor versions.
	apiVersion = "v3.6"
	fields     = "product_name,generic_name,brands,quantity,categories_tags"

	// Product reads are limited to 15 per minute per IP address, and exceeding it can get the
	// address banned. Three at once plus one every five seconds stays within that.
	requestInterval = 5 * time.Second
	requestBurst    = 3

	// notFoundTTL is how long an unknown barcode is remembered before it is requested again.
	notFoundTTL = 24 * time.Hour
)

var ErrNotFound = errors.New("openfoodfacts: product not found")

type Config struct {
	BaseURL string
	// UserAgent identifies the application, as the API terms require.
	UserAgent  string
	Timeout    time.Duration
	HTTPClient *http.Client
}

// Product is the subset of product data this package requests.
type Product struct {
	Name        string
	GenericName string
	Brand       string
	// Quantity is the package size as printed, e.g. "500 g".
	Quantity   string
	Categories []string
}

// productResponse is the API's answer to a product request.
type productResponse struct {
	Product productData `json:"product"`
}

type productData struct {
	Name           string   `json:"product_name"`
	GenericName    string   `json:"generic_name"`
	Brands         string   `json:"brands"`
	Quantity       string   `json:"quantity"`
	CategoriesTags []string `json:"categories_tags"`
}

type Client struct {
	baseURL   string
	userAgent string
	timeout   time.Duration
	http      *http.Client
	limiter   *rate.Limiter

	mu       sync.Mutex
	notFound map[string]time.Time
}

func New(cfg Config) (*Client, error) {
	if cfg.BaseURL == "" || cfg.UserAgent == "" {
		return nil, errors.New("openfoodfacts: base URL and user agent are required")
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Transport: otelhttp.NewTransport(http.DefaultTransport,
			otelhttp.WithSpanOptions(trace.WithAttributes(semconv.ServicePeerName("openfoodfacts"))))}
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}

	return &Client{
		baseURL:   strings.TrimRight(cfg.BaseURL, "/"),
		userAgent: cfg.UserAgent,
		timeout:   timeout,
		http:      httpClient,
		limiter:   rate.NewLimiter(rate.Every(requestInterval), requestBurst),
		notFound:  map[string]time.Time{},
	}, nil
}

// Product returns the product with the given barcode, or ErrNotFound. It fails without sending a
// request when the rate limit would delay it past the timeout.
func (c *Client) Product(ctx context.Context, code string) (*Product, error) {
	if c.knownMissing(code) {
		return nil, ErrNotFound
	}

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	if err := c.limiter.Wait(ctx); err != nil {
		return nil, fmt.Errorf("openfoodfacts: %w", err)
	}

	// product_type=all redirects to the sister database that has the product.
	query := url.Values{"fields": {fields}, "product_type": {"all"}}
	target := fmt.Sprintf("%s/api/%s/product/%s?%s", c.baseURL, apiVersion, url.PathEscape(code), query.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, fmt.Errorf("openfoodfacts: %w", err)
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("openfoodfacts: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		c.rememberMissing(code)
		return nil, ErrNotFound
	default:
		return nil, fmt.Errorf("openfoodfacts: status %d", resp.StatusCode)
	}

	var body productResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return nil, fmt.Errorf("openfoodfacts: decode response: %w", err)
	}

	p := body.Product
	product := &Product{
		Name:        strings.TrimSpace(p.Name),
		GenericName: strings.TrimSpace(p.GenericName),
		Quantity:    strings.TrimSpace(p.Quantity),
		Categories:  categories(p.CategoriesTags),
	}
	// Brands are comma separated with the main brand first.
	brand, _, _ := strings.Cut(p.Brands, ",")
	product.Brand = strings.TrimSpace(brand)

	// Volunteers sometimes add a barcode without naming the product, which identifies nothing.
	if product.Name == "" {
		product.Name = product.GenericName
	}
	if product.Name == "" {
		c.rememberMissing(code)
		return nil, ErrNotFound
	}
	return product, nil
}

// categories turns English taxonomy tags such as "en:dry-pastas" into "dry pastas". Tags in other
// languages are entries the taxonomy doesn't know.
func categories(tags []string) []string {
	out := []string{}
	for _, tag := range tags {
		if name, ok := strings.CutPrefix(tag, "en:"); ok && name != "" {
			out = append(out, strings.ReplaceAll(name, "-", " "))
		}
	}
	return out
}

func (c *Client) knownMissing(code string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	at, ok := c.notFound[code]
	if ok && time.Since(at) >= notFoundTTL {
		delete(c.notFound, code)
		return false
	}
	return ok
}

func (c *Client) rememberMissing(code string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.notFound[code] = time.Now()
}
