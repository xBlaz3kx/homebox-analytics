# API

The full contract is in [`api/openapi.yaml`](../api/openapi.yaml).

| Method | Path | Purpose |
|---|---|---|
| GET | `/api/v1/items/lookup?code=&vendor=&vendor_only=&q=&limit=` | Resolve a code and/or text to candidates |
| POST | `/api/v1/scan` | Resolve and record an event in one call (409 with candidates if not confident) |
| POST/GET | `/api/v1/items/{id}/events` | Record a `purchase` / `consume` / `adjust`, or list events |
| PATCH | `/api/v1/events/{id}` | Correct the price, weight or volume, currency or vendor of a purchase |
| POST | `/api/v1/items/{id}/reconcile` | Compare a count with Homebox (`apply: true` to write it) |
| POST | `/api/v1/reconcile` | Batch stock-take |
| GET | `/api/v1/reconciliations` | Reconciliation history |
| POST/DELETE | `/api/v1/codes`, `/api/v1/codes/{id}` | Manage code links; `GET /api/v1/items/{id}/codes` lists them |
| GET/POST | `/api/v1/charts` | Time series per item, category or total |
| GET | `/api/v1/prices/changes` | Items whose price changed most |
| GET | `/api/v1/prices/vendors` | Average price of items per vendor |
| POST | `/api/v1/sync` | Sync now |
| GET | `/healthz`, `/readyz` | Liveness / dependency readiness |
| POST | `/mcp` | MCP server for LLM clients, see [mcp.md](mcp.md) |
| POST | `/mcp/homebox` | MCP server that edits Homebox items, locations and tags (disabled by default), see [mcp.md](mcp.md#homebox-server) |

## Prices

A purchase can be priced in two ways:

- **Per unit:** `unit_price` is the price of one unit as the item is counted in Homebox.
- **Per kg or litre:** `measure` with an `amount`, `unit` and `price`, for goods sold by weight or volume. The unit price is calculated from it, so spend stays correct.

```bash
# one tray of minced meat, 634 g at 8.99 per kg
curl -X POST localhost:8080/api/v1/items/$ID/events \
  -d '{"type":"purchase","quantity":1,"measure":{"amount":634,"unit":"g","price":8.99},"currency":"EUR"}'
```

`amount` is the total for the whole purchase, and `price` is always per kg or litre, whatever the unit. The price can be left out when a `unit_price` is sent, which makes different pack sizes comparable. If the item is itself counted in kg in Homebox, `unit_price` already is the price per kg.

Four ways to read prices back:

- `/api/v1/charts?metric=price&items=...` is the average price paid per item over time.
- `/api/v1/charts?metric=price_index&categories=...` is the price level of a category, starting at 100. A value of 108 means prices rose 8%.
- `/api/v1/prices/changes?direction=up` lists what got more expensive.
- `/api/v1/prices/vendors?items=...` is the average price per vendor, cheapest first. Purchases without a vendor are left out and counted in `skipped`.

Prices are per kg or litre once an item has a purchase with a measure, and per unit otherwise. Purchases that can't be compared (no price, another currency, or no weight) are left out; `/api/v1/prices/changes` and `/api/v1/prices/vendors` count them in `skipped`. Add the missing details with `PATCH /api/v1/events/{id}`.

See [architecture.md](architecture.md) for how lookups are matched and how quantities flow back to Homebox.
