package catalog

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/barcode"
	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/vendor"
)

type CodeRepository interface {
	// Find returns the link for code, preferring a vendor-specific link over a global one.
	// Vendor names are compared by vendor.Key.
	Find(ctx context.Context, code barcode.Code, vendor string) (*CodeLink, error)
	Upsert(ctx context.Context, link CodeLink) (*CodeLink, error)
	ListByItem(ctx context.Context, itemID string) ([]CodeLink, error)
	Delete(ctx context.Context, id string) error
}

type VendorRepository interface {
	// ListVendors returns the vendors each item was purchased from or has linked codes of, most
	// used first. The same vendor may appear in several spellings.
	ListVendors(ctx context.Context) (map[string][]string, error)
}

type PostgresCodeRepository struct {
	pool *pgxpool.Pool
}

func NewPostgresCodeRepository(pool *pgxpool.Pool) *PostgresCodeRepository {
	return &PostgresCodeRepository{pool: pool}
}

const codeColumns = `id::text, code, code_type, item_id, source, vendor, created_at`

func scanLink(row pgx.Row) (*CodeLink, error) {
	var l CodeLink
	err := row.Scan(&l.ID, &l.Code, &l.CodeType, &l.ItemID, &l.Source, &l.Vendor, &l.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &l, err
}

func (r *PostgresCodeRepository) Find(ctx context.Context, code barcode.Code, vendorName string) (*CodeLink, error) {
	links, err := r.list(ctx, `
		SELECT `+codeColumns+` FROM item_codes
		WHERE code_type = $1 AND code = $2
		ORDER BY (vendor = $3) DESC, created_at DESC`, code.Type, code.Value, vendorName)
	if err != nil {
		return nil, err
	}
	for _, key := range []string{vendor.Key(vendorName), ""} {
		for _, l := range links {
			if vendor.Key(l.Vendor) == key {
				return &l, nil
			}
		}
	}
	return nil, ErrNotFound
}

// Upsert stores the link. A link of the same code and vendor is replaced even if the vendor was
// spelled differently.
func (r *PostgresCodeRepository) Upsert(ctx context.Context, l CodeLink) (*CodeLink, error) {
	l.Vendor = strings.TrimSpace(l.Vendor)
	existing, err := r.Find(ctx, barcode.Code{Value: l.Code, Type: l.CodeType}, l.Vendor)
	switch {
	case err == nil && vendor.Same(existing.Vendor, l.Vendor):
		l.Vendor = existing.Vendor
	case err != nil && !errors.Is(err, ErrNotFound):
		return nil, err
	}

	return scanLink(r.pool.QueryRow(ctx, `
		INSERT INTO item_codes (code, code_type, item_id, source, vendor)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (code_type, code, vendor) DO UPDATE SET item_id = EXCLUDED.item_id, source = EXCLUDED.source
		RETURNING `+codeColumns, l.Code, l.CodeType, l.ItemID, l.Source, l.Vendor))
}

func (r *PostgresCodeRepository) ListByItem(ctx context.Context, itemID string) ([]CodeLink, error) {
	return r.list(ctx, `SELECT `+codeColumns+` FROM item_codes WHERE item_id = $1 ORDER BY created_at`, itemID)
}

func (r *PostgresCodeRepository) list(ctx context.Context, query string, args ...any) ([]CodeLink, error) {
	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	links := []CodeLink{}
	for rows.Next() {
		l, err := scanLink(rows)
		if err != nil {
			return nil, err
		}
		links = append(links, *l)
	}
	return links, rows.Err()
}

func (r *PostgresCodeRepository) Delete(ctx context.Context, id string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM item_codes WHERE id::text = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *PostgresCodeRepository) ListVendors(ctx context.Context) (map[string][]string, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT item_id, vendor FROM (
			SELECT item_id, vendor FROM events WHERE type = 'purchase' AND vendor <> ''
			UNION ALL
			SELECT item_id, vendor FROM item_codes WHERE vendor <> ''
		) v
		GROUP BY item_id, vendor
		ORDER BY item_id, count(*) DESC, vendor`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	vendors := map[string][]string{}
	for rows.Next() {
		var itemID, name string
		if err := rows.Scan(&itemID, &name); err != nil {
			return nil, err
		}
		vendors[itemID] = append(vendors[itemID], name)
	}
	return vendors, rows.Err()
}
