package products

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/database"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Migrate applies all pending migrations. The version table is separate so that the service can
// share a database with the analytics service.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	sub, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return err
	}
	return database.MigrateFS(ctx, pool, sub, "products_db_version")
}

type Repository interface {
	// Save creates or replaces records and links them to products. It returns the IDs of products
	// that changed, including ones that no longer exist because they were joined into another.
	Save(ctx context.Context, records []Record) (changed []string, err error)
	// Delete removes records of a source and returns changed products like Save. Unknown IDs are ignored.
	Delete(ctx context.Context, source string, externalIDs []string) (changed []string, err error)
	// Versions returns the version of each record of a source by external ID.
	Versions(ctx context.Context, source string) (map[string]string, error)
	// FindByCode returns the products with a code. Codes of the given vendor win over codes stored
	// without one.
	FindByCode(ctx context.Context, code Code) ([]Product, error)
	// List returns the products with the given IDs that exist, in no particular order.
	List(ctx context.Context, ids []string) ([]Product, error)
	// ListPage returns up to limit products in ID order, starting after the given ID or, when it is
	// empty, with the first.
	ListPage(ctx context.Context, after string, limit int) ([]Product, error)
}

type PostgresRepository struct {
	pool *pgxpool.Pool
}

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

// inLinkTx runs fn in a transaction. Only one runs at a time, because linking reads records that a
// concurrent write could be changing.
func (r *PostgresRepository) inLinkTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('product_records'))`); err != nil {
			return err
		}
		return fn(tx)
	})
}

func (r *PostgresRepository) Save(ctx context.Context, records []Record) (changed []string, err error) {
	// When a record occurs twice, the last one wins.
	latest := make(map[recordKey]Record, len(records))
	for _, rec := range records {
		latest[recordKey{rec.Source, rec.ExternalID}] = rec
	}
	if len(latest) == 0 {
		return nil, nil
	}

	err = r.inLinkTx(ctx, func(tx pgx.Tx) error {
		productIDs, err := saveRecords(ctx, tx, latest)
		if err != nil {
			return fmt.Errorf("save records: %w", err)
		}
		changed, err = relink(ctx, tx, productIDs)
		return err
	})
	return changed, err
}

type recordKey struct {
	Source     string
	ExternalID string
}

// saveRecords stores records and returns their products. A new record starts as a product of its own.
func saveRecords(ctx context.Context, tx pgx.Tx, records map[recordKey]Record) (productIDs []string, err error) {
	products, err := assignProducts(ctx, tx, slices.Collect(maps.Keys(records)))
	if err != nil {
		return nil, err
	}

	var (
		upserts   pgx.Batch
		recordIDs []int64
		codes     [][]any
	)
	for key, r := range records {
		upserts.Queue(`
			INSERT INTO product_records (product_id, source, external_id, version, name, brand, size, categories, description)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			ON CONFLICT (source, external_id) DO UPDATE SET version = EXCLUDED.version, name = EXCLUDED.name,
				brand = EXCLUDED.brand, size = EXCLUDED.size, categories = EXCLUDED.categories,
				description = EXCLUDED.description, updated_at = now()
			RETURNING id`,
			products[key], r.Source, r.ExternalID, r.Version, r.Name, r.Brand, r.Size, r.Categories, r.Description,
		).QueryRow(func(row pgx.Row) error {
			var id int64
			if err := row.Scan(&id); err != nil {
				return fmt.Errorf("%s/%s: %w", r.Source, r.ExternalID, err)
			}
			recordIDs = append(recordIDs, id)
			for _, c := range r.Codes {
				var linkKey *string
				if k := c.linkKey(); k != "" {
					linkKey = &k
				}
				codes = append(codes, []any{id, c.Value, string(c.Type), c.Vendor, vendorKey(c.Vendor), linkKey})
			}
			return nil
		})
	}
	if err := tx.SendBatch(ctx, &upserts).Close(); err != nil {
		return nil, err
	}

	if _, err := tx.Exec(ctx, `DELETE FROM product_codes WHERE record_id = ANY($1)`, recordIDs); err != nil {
		return nil, fmt.Errorf("replace codes: %w", err)
	}
	_, err = tx.CopyFrom(ctx, pgx.Identifier{"product_codes"},
		[]string{"record_id", "code", "code_type", "vendor", "vendor_key", "link_key"}, pgx.CopyFromRows(codes))
	if err != nil {
		return nil, fmt.Errorf("replace codes: %w", err)
	}
	return slices.Collect(maps.Values(products)), nil
}

// assignProducts returns the product of each record, creating one for records that aren't stored yet.
func assignProducts(ctx context.Context, tx pgx.Tx, keys []recordKey) (map[recordKey]string, error) {
	sources, externalIDs := make([]string, len(keys)), make([]string, len(keys))
	for i, k := range keys {
		sources[i], externalIDs[i] = k.Source, k.ExternalID
	}
	rows, err := tx.Query(ctx, `
		SELECT source, external_id, product_id::text FROM product_records
		WHERE (source, external_id) IN (SELECT * FROM unnest($1::text[], $2::text[]))`, sources, externalIDs)
	if err != nil {
		return nil, err
	}
	products := make(map[recordKey]string, len(keys))
	var (
		key recordKey
		id  string
	)
	_, err = pgx.ForEachRow(rows, []any{&key.Source, &key.ExternalID, &id}, func() error {
		products[key] = id
		return nil
	})
	if err != nil {
		return nil, err
	}

	created, err := newProducts(ctx, tx, len(keys)-len(products))
	if err != nil {
		return nil, err
	}
	for _, k := range keys {
		if _, ok := products[k]; !ok {
			products[k], created = created[0], created[1:]
		}
	}
	return products, nil
}

func newProducts(ctx context.Context, tx pgx.Tx, n int) ([]string, error) {
	if n == 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `
		INSERT INTO products (id) SELECT gen_random_uuid() FROM generate_series(1, $1) RETURNING id::text`, n)
	if err != nil {
		return nil, fmt.Errorf("create products: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("create products: %w", err)
	}
	return ids, nil
}

func (r *PostgresRepository) Delete(ctx context.Context, source string, externalIDs []string) (changed []string, err error) {
	err = r.inLinkTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			DELETE FROM product_records WHERE source = $1 AND external_id = ANY($2)
			RETURNING product_id::text`, source, externalIDs)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		changed, err = relink(ctx, tx, ids)
		return err
	})
	return changed, err
}

// relink regroups the records of the given products, and of products they now share a code with.
// It returns every product that took part, including ones it created or removed.
func relink(ctx context.Context, tx pgx.Tx, productIDs []string) ([]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT r.id, r.product_id::text, p.seq,
			ARRAY(SELECT link_key FROM product_codes WHERE record_id = r.id AND link_key IS NOT NULL)
		FROM product_records r
		JOIN products p ON p.id = r.product_id
		WHERE r.product_id = ANY($1::uuid[]) OR r.product_id IN (
			SELECT other.product_id
			FROM product_records mine
			JOIN product_codes a ON a.record_id = mine.id
			JOIN product_codes b ON b.link_key = a.link_key
			JOIN product_records other ON other.id = b.record_id
			WHERE mine.product_id = ANY($1::uuid[])
		)`, productIDs)
	if err != nil {
		return nil, fmt.Errorf("load linked records: %w", err)
	}
	records, err := pgx.CollectRows(rows, pgx.RowToStructByPos[linkRecord])
	if err != nil {
		return nil, fmt.Errorf("load linked records: %w", err)
	}

	changed := slices.Clone(productIDs)
	for _, r := range records {
		changed = append(changed, r.ProductID)
	}
	groups := link(records)
	split := 0
	for _, g := range groups {
		if g.ProductID == "" {
			split++
		}
	}
	created, err := newProducts(ctx, tx, split)
	if err != nil {
		return nil, err
	}
	changed = append(changed, created...)

	var updates pgx.Batch
	for _, g := range groups {
		if g.ProductID == "" {
			g.ProductID, created = created[0], created[1:]
		}
		updates.Queue(`UPDATE product_records SET product_id = $1 WHERE id = ANY($2) AND product_id <> $1`, g.ProductID, g.Records)
	}
	if err := tx.SendBatch(ctx, &updates).Close(); err != nil {
		return nil, fmt.Errorf("link records: %w", err)
	}

	slices.Sort(changed)
	changed = slices.Compact(changed)
	_, err = tx.Exec(ctx, `
		DELETE FROM products p WHERE p.id = ANY($1::uuid[])
			AND NOT EXISTS (SELECT 1 FROM product_records r WHERE r.product_id = p.id)`, changed)
	if err != nil {
		return nil, fmt.Errorf("delete empty products: %w", err)
	}
	return changed, nil
}

func (r *PostgresRepository) Versions(ctx context.Context, source string) (map[string]string, error) {
	rows, err := r.pool.Query(ctx, `SELECT external_id, version FROM product_records WHERE source = $1`, source)
	if err != nil {
		return nil, err
	}
	versions := map[string]string{}
	var id, version string
	_, err = pgx.ForEachRow(rows, []any{&id, &version}, func() error {
		versions[id] = version
		return nil
	})
	return versions, err
}

func (r *PostgresRepository) FindByCode(ctx context.Context, code Code) ([]Product, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT r.product_id::text, c.vendor_key
		FROM product_codes c JOIN product_records r ON r.id = c.record_id
		WHERE c.code_type = $1 AND c.code = $2 AND c.vendor_key IN ($3, '')`, code.Type, code.Value, vendorKey(code.Vendor))
	if err != nil {
		return nil, err
	}
	var exact, unscoped []string
	var id, vendor string
	_, err = pgx.ForEachRow(rows, []any{&id, &vendor}, func() error {
		if vendor != "" {
			exact = append(exact, id)
		} else {
			unscoped = append(unscoped, id)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(exact) > 0 {
		return r.List(ctx, exact)
	}
	return r.List(ctx, unscoped)
}

func (r *PostgresRepository) List(ctx context.Context, ids []string) ([]Product, error) {
	if len(ids) == 0 {
		return []Product{}, nil
	}
	return r.list(ctx, `WHERE r.product_id::text = ANY($1)`, ids)
}

func (r *PostgresRepository) ListPage(ctx context.Context, after string, limit int) ([]Product, error) {
	return r.list(ctx, `WHERE r.product_id IN (
		SELECT id FROM products WHERE id > COALESCE(NULLIF($1, '')::uuid, '00000000-0000-0000-0000-000000000000')
		ORDER BY id LIMIT $2
	)`, after, limit)
}

func (r *PostgresRepository) list(ctx context.Context, where string, args ...any) ([]Product, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT r.product_id::text, r.source, r.external_id, r.name, r.brand, r.size, r.categories, r.description, r.updated_at,
			COALESCE((
				SELECT jsonb_agg(jsonb_build_object('value', c.code, 'type', c.code_type, 'vendor', c.vendor)
					ORDER BY c.vendor_key, c.code)
				FROM product_codes c WHERE c.record_id = r.id
			), '[]')
		FROM product_records r `+where+`
		ORDER BY r.product_id`, args...)
	if err != nil {
		return nil, err
	}

	out := []Product{}
	var (
		current string
		records []Record
	)
	flush := func() {
		if len(records) > 0 {
			out = append(out, combine(current, records))
		}
		records = nil
	}

	var (
		id    string
		rec   Record
		codes []byte
	)
	_, err = pgx.ForEachRow(rows, []any{
		&id, &rec.Source, &rec.ExternalID, &rec.Name, &rec.Brand, &rec.Size, &rec.Categories, &rec.Description, &rec.UpdatedAt, &codes,
	}, func() error {
		if id != current {
			flush()
			current = id
		}
		r := rec
		r.Codes = nil
		if err := json.Unmarshal(codes, &r.Codes); err != nil {
			return fmt.Errorf("decode codes: %w", err)
		}
		records = append(records, r)
		return nil
	})
	if err != nil {
		return nil, err
	}
	flush()
	return out, nil
}
