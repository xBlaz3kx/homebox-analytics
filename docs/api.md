# API

The full contract is in [`api/openapi.yaml`](../api/openapi.yaml).

| Method | Path | Purpose |
|---|---|---|
| GET | `/api/v1/items/lookup?code=&vendor=&q=&limit=` | Resolve a code and/or text to candidates |
| POST | `/api/v1/scan` | Resolve and record an event in one call (409 with candidates if not confident) |
| POST/GET | `/api/v1/items/{id}/events` | Record a `purchase` / `consume` / `adjust`, or list events |
| PATCH | `/api/v1/events/{id}` | Correct the price, weight or volume, currency or vendor of a purchase |
| POST | `/api/v1/items/{id}/reconcile` | Compare a count with Homebox (`apply: true` to write it) |
| POST | `/api/v1/reconcile` | Batch stock-take |
| GET | `/api/v1/reconciliations` | Reconciliation history |
| POST/DELETE | `/api/v1/codes`, `/api/v1/codes/{id}` | Manage code links; `GET /api/v1/items/{id}/codes` lists them |
| GET/POST | `/api/v1/charts` | Time series per item, category or total |
| POST | `/api/v1/sync` | Sync now |
| GET | `/healthz`, `/readyz` | Liveness / dependency readiness |
| POST | `/mcp` | MCP server for LLM clients, see [mcp.md](mcp.md) |
| POST | `/mcp/homebox` | MCP server that edits Homebox items, locations and tags (disabled by default), see [mcp.md](mcp.md#homebox-server) |

## Prices

A purchase can be priced in two ways:

- **Per unit:** `unit_price` is the price of one unit as the item is counted in Homebox.
- **Per kg or litre:** `measure_price` with `measure` and `measure_unit`, for goods sold by weight or volume. The unit price is calculated from it, so spend stays correct.

```bash
# one tray of minced meat, 634 g at 8.99 per kg
curl -X POST localhost:8080/api/v1/items/$ID/events \
  -d '{"type":"purchase","quantity":1,"measure":634,"measure_unit":"g","measure_price":8.99,"currency":"EUR"}'
```

`measure` is the total for the whole purchase, not per unit. It can also be sent with a `unit_price`, which makes different pack sizes comparable. If the item is itself counted in kg in Homebox, `unit_price` already is the price per kg.

See [architecture.md](architecture.md) for how lookups are matched and how quantities flow back to Homebox.
