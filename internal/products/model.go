// Package products is a catalog of products, owned or not, supplied by several sources. Records
// that share a barcode are linked into one product, which can be found by code, name and other text.
package products

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/barcode"
)

// Sources this service fills itself. Every other source is supplied over the API.
const (
	SourceHomebox       = "homebox"
	SourceOpenFoodFacts = "openfoodfacts"
)

type MatchType string

const (
	MatchExact  MatchType = "exact"
	MatchHybrid MatchType = "hybrid"
	MatchNone   MatchType = "none"
)

var (
	ErrNotFound   = errors.New("not found")
	ErrEmptyQuery = errors.New("code or q is required")
)

// ValidationError is a problem with the caller's input.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// Code is a product code. Barcodes are global, other codes belong to the vendor that uses them.
type Code struct {
	Value  string       `json:"value"`
	Type   barcode.Type `json:"type"`
	Vendor string       `json:"vendor,omitempty"`
}

// Record is one source's description of a product. ExternalID identifies it within the source,
// e.g. a Homebox item ID.
type Record struct {
	Source     string `json:"source"`
	ExternalID string `json:"external_id"`
	// Version changes when the source changes the record. Only sources that are polled use it.
	Version string `json:"-"`
	Name    string `json:"name"`
	Brand   string `json:"brand,omitempty"`
	// Size is the package size as printed, e.g. "500 g".
	Size        string    `json:"size,omitempty"`
	Categories  []string  `json:"categories"`
	Description string    `json:"description,omitempty"`
	Codes       []Code    `json:"codes"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// RecordRef is a record as listed by a source, without its content.
type RecordRef struct {
	ExternalID string
	Version    string
}

// Product combines the records of one product. Each field comes from the first record that has it:
// Homebox, then sources supplied over the API, then Open Food Facts.
type Product struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Brand       string   `json:"brand,omitempty"`
	Size        string   `json:"size,omitempty"`
	Categories  []string `json:"categories"`
	Description string   `json:"description,omitempty"`
	Codes       []Code   `json:"codes"`
	Records     []Record `json:"records"`
}

func sourceRank(source string) int {
	switch source {
	case SourceHomebox:
		return 0
	case SourceOpenFoodFacts:
		return 2
	default:
		return 1
	}
}

// combine builds a product from its records, of which there is at least one.
func combine(id string, records []Record) Product {
	slices.SortStableFunc(records, func(a, b Record) int {
		return cmp.Or(cmp.Compare(sourceRank(a.Source), sourceRank(b.Source)),
			cmp.Compare(a.Source, b.Source), cmp.Compare(a.ExternalID, b.ExternalID))
	})

	p := Product{ID: id, Categories: []string{}, Codes: []Code{}, Records: records}
	for _, r := range records {
		p.Name = cmp.Or(p.Name, r.Name)
		p.Brand = cmp.Or(p.Brand, r.Brand)
		p.Size = cmp.Or(p.Size, r.Size)
		p.Description = cmp.Or(p.Description, r.Description)
		for _, c := range r.Categories {
			if !slices.ContainsFunc(p.Categories, func(o string) bool { return strings.EqualFold(o, c) }) {
				p.Categories = append(p.Categories, c)
			}
		}
		for _, c := range r.Codes {
			if !slices.ContainsFunc(p.Codes, c.same) {
				p.Codes = append(p.Codes, c)
			}
		}
	}
	return p
}

// OtherNames returns the names used by other sources, so that each of them finds the product.
func (p Product) OtherNames() []string {
	seen := []string{strings.ToLower(p.Name)}
	var names []string
	for _, r := range p.Records {
		if key := strings.ToLower(r.Name); !slices.Contains(seen, key) {
			seen = append(seen, key)
			names = append(names, r.Name)
		}
	}
	return names
}

// inSources reports whether the product has a record from any of the sources. None means all.
func (p Product) inSources(sources []string) bool {
	return len(sources) == 0 || slices.ContainsFunc(p.Records, func(r Record) bool { return slices.Contains(sources, r.Source) })
}

func (c Code) same(o Code) bool {
	return c.Type == o.Type && c.Value == o.Value && vendorKey(c.Vendor) == vendorKey(o.Vendor)
}

// global reports whether the code means the same product in every store.
func (c Code) global() bool {
	return c.Type != barcode.TypeOther && !storeInternal(c)
}

// linkKey is equal for records of the same product. It is empty for a store's own code without the
// store, since another store can use the same code for something else.
func (c Code) linkKey() string {
	vendor := vendorKey(c.Vendor)
	if !c.global() && vendor == "" {
		return ""
	}
	return fmt.Sprintf("%s|%s|%s", c.Type, c.Value, vendor)
}

// storeInternal reports barcodes that GS1 reserves for use inside one store, such as goods weighed
// at the counter.
func storeInternal(c Code) bool {
	switch c.Type {
	case barcode.TypeEAN8:
		return c.Value[0] == '0' || c.Value[0] == '2'
	case barcode.TypeEAN13:
		return c.Value[0] == '2' || strings.HasPrefix(c.Value, "02") || strings.HasPrefix(c.Value, "04")
	default:
		return false
	}
}

// normalizeCode cleans up a code and drops the vendor where it makes no difference.
func normalizeCode(value, vendor string) Code {
	n := barcode.Normalize(value)
	c := Code{Value: n.Value, Type: n.Type}
	if c.Value != "" && !c.global() && vendorKey(vendor) != "" {
		c.Vendor = strings.TrimSpace(vendor)
	}
	return c
}

// vendorKey makes spellings such as "LIDL" and " Lidl " compare equal.
func vendorKey(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, norm.NFKD.String(name))
}

type CodeInput struct {
	Value  string `json:"value"`
	Vendor string `json:"vendor"`
}

// Input is a record as supplied by a source.
type Input struct {
	ExternalID  string      `json:"external_id"`
	Name        string      `json:"name"`
	Brand       string      `json:"brand"`
	Size        string      `json:"size"`
	Categories  []string    `json:"categories"`
	Description string      `json:"description"`
	Codes       []CodeInput `json:"codes"`
}

// record validates the input and normalizes its codes.
func (in Input) record(source string) (Record, error) {
	r := Record{
		Source:      source,
		ExternalID:  strings.TrimSpace(in.ExternalID),
		Name:        strings.TrimSpace(in.Name),
		Brand:       strings.TrimSpace(in.Brand),
		Size:        strings.TrimSpace(in.Size),
		Categories:  []string{},
		Description: strings.TrimSpace(in.Description),
		Codes:       []Code{},
	}
	if r.ExternalID == "" || r.Name == "" {
		return Record{}, &ValidationError{"external_id and name are required"}
	}
	for _, c := range in.Categories {
		if c = strings.TrimSpace(c); c != "" && !slices.Contains(r.Categories, c) {
			r.Categories = append(r.Categories, c)
		}
	}
	for _, c := range in.Codes {
		if code := normalizeCode(c.Value, c.Vendor); code.Value != "" && !slices.ContainsFunc(r.Codes, code.same) {
			r.Codes = append(r.Codes, code)
		}
	}
	return r, nil
}

var sourceNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// checkWritableSource rejects sources that can't be written over the API.
func checkWritableSource(source string) error {
	if source == SourceHomebox || source == SourceOpenFoodFacts {
		return &ValidationError{fmt.Sprintf("source %q is filled by this service", source)}
	}
	if !sourceNameRe.MatchString(source) {
		return &ValidationError{"source must be lower case letters, digits, - and _, at most 64 characters"}
	}
	return nil
}

// Query identifies a product by code and/or free text.
type Query struct {
	Code   string
	Vendor string
	Text   string
	// Sources limits the search to products that have a record from any of them.
	Sources []string
	Limit   int
}

type Match struct {
	Product
	// Score ranks matches within one result only. Similarity is comparable between results.
	Score      float64 `json:"score"`
	Similarity float64 `json:"similarity,omitempty"`
}

type Result struct {
	MatchType MatchType `json:"match_type"`
	// Confident tells whether the first match can be used without asking anyone.
	Confident bool    `json:"confident"`
	Code      *Code   `json:"code,omitempty"`
	Products  []Match `json:"products"`
}

// SyncStats counts what one sync changed in the records of its source and in the index.
type SyncStats struct {
	RecordsSaved   int
	RecordsDeleted int
	Products       int
	Indexed        int
	Unindexed      int
}
