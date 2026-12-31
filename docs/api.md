# API

The full contract is in [`api/openapi.yaml`](../api/openapi.yaml).

| Method | Path | Purpose |
|---|---|---|
| GET | `/api/v1/items/lookup?code=&vendor=&q=&limit=` | Resolve a code and/or text to candidates |
| POST | `/api/v1/scan` | Resolve and record an event in one call (409 with candidates if not confident) |
| POST/GET | `/api/v1/items/{id}/events` | Record a `purchase` / `consume` / `adjust`, or list events |
| POST | `/api/v1/items/{id}/reconcile` | Compare a count with Homebox (`apply: true` to write it) |
| POST | `/api/v1/reconcile` | Batch stock-take |
| GET | `/api/v1/reconciliations` | Reconciliation history |
| POST/DELETE | `/api/v1/codes`, `/api/v1/codes/{id}` | Manage code links; `GET /api/v1/items/{id}/codes` lists them |
| GET/POST | `/api/v1/charts` | Time series per item, category or total |
| POST | `/api/v1/sync` | Sync now |
| GET | `/healthz`, `/readyz` | Liveness / dependency readiness |
| GET | `/api/v1/recap?year=&timezone=&limit=` | Yearly recap: new items, top consumables, biggest spend and trends |
| GET | `/api/v1/recap.pdf?year=&timezone=&limit=` | The same recap as a PDF, one slide per topic |
| POST | `/mcp` | MCP server for LLM clients, see [mcp.md](mcp.md) |
| POST | `/mcp/homebox` | MCP server that edits Homebox items, locations and tags (disabled by default), see [mcp.md](mcp.md#homebox-server) |

## Yearly recap

```bash
curl "localhost:8080/api/v1/recap?year=2026&timezone=Europe/Ljubljana"
curl -o recap-2026.pdf "localhost:8080/api/v1/recap.pdf?year=2026&timezone=Europe/Ljubljana"
```

Without a `year`, December returns the current year and any other month the previous one.

- **New items** are items created in Homebox that year. Archived items count, deleted ones can't.
- **Top consumables** are ranked by quantity, in whatever unit each item is counted.
- **Spend** is the priced purchases plus, for items added that year without any recorded purchase, the Homebox purchase price times the quantity added. `logged` and `homebox` show the split. Homebox prices are taken to be in `pricing.default_currency` and are dated by when the item was created.
- **Trends** compare matching dates only. If the history starts on 10 November 2026, the 2027 recap compares 10 November to 31 December of both years; see `compared`. Without any history of the previous year, only new items have a trend.
- `purchases.unpriced` counts purchases without a price.

See [architecture.md](architecture.md) for how lookups are matched and how quantities flow back to Homebox.
