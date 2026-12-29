# MCP server

The service has a built-in [Model Context Protocol](https://modelcontextprotocol.io) server, so LLM clients (Claude, n8n AI agents, Home Assistant and others) can manage the inventory in plain language: "we finished a bag of rice", "I bought 3 coffees at 4.20 each", "how much detergent did we use this year?".

It is served over Streamable HTTP (stateless, JSON responses) on the same port as the REST API, at `/mcp` by default.

## Connecting

Claude Code:

```bash
claude mcp add --transport http homebox http://<host>:8080/mcp
```

Any other client that supports Streamable HTTP takes the same URL, for example n8n's *MCP Client Tool* node or the MCP Inspector (`npx @modelcontextprotocol/inspector`).

## Tools

| Tool | What it does |
|---|---|
| `search_items` | Search Homebox items by name/keyword and tags |
| `get_item` | Full item details plus its linked product codes |
| `list_tags` | List Homebox tags (categories) |
| `lookup_item` | Resolve a barcode, vendor code or receipt line to candidate items and the stores they are known from, optionally limited to one store |
| `record_event` | Record a `purchase` / `consume` / `adjust` and update the Homebox quantity |
| `correct_purchase` | Fix the price, weight or volume, currency or vendor of a recorded purchase |
| `scan` | Resolve and record in one step; returns candidates instead if the match isn't confident |
| `list_events` | Stock event history of an item |
| `reconcile` | Stock-take: preview differences, or apply counted quantities |
| `list_reconciliations` | Past stock-takes |
| `link_code` / `list_codes` / `delete_code` | Manage product code links |
| `get_chart` | Usage, purchases, spend, stock level or prices over time |
| `list_price_changes` | Items whose price rose or fell most |
| `compare_vendor_prices` | Average price of items per store, cheapest first |
| `sync_catalog` | Re-index Homebox items for lookup now |

Read-only tools carry the `readOnlyHint` annotation; `reconcile` and `delete_code` are marked destructive, so clients that ask for confirmation will do so there.

Quantities only change through the ledger (`record_event`, `scan`, `reconcile`), so every change made by an assistant ends up in the history. Creating, editing or deleting Homebox items, locations and tags is left to the [Homebox server](#homebox-server).

The server instructions and tool descriptions are templates in [`internal/service/mcp/templates`](../internal/service/mcp/templates).

## Homebox server

A second MCP server, at `/mcp/homebox`, edits the Homebox inventory itself: items, locations and tags. It is separate so you can give an assistant stock tracking without the ability to delete things, and it is **disabled by default**.

```bash
claude mcp add --transport http homebox-edit http://<host>:8080/mcp/homebox
```

| Tool | What it does |
|---|---|
| `search_items` / `get_item` | Find items and read their details |
| `create_item` | Create an item in a location, optionally with a starting quantity |
| `update_item` | Edit name, description, notes, manufacturer, model/serial number, store, location (move), tags or archived state |
| `delete_item` | Delete an item and its product code links |
| `list_locations` | The location tree as a flat list with full paths, optionally with items |
| `create_location` / `update_location` / `delete_location` | Manage locations; moving one is `update_location` with a new `parent_id` |
| `list_tags` / `create_tag` / `update_tag` / `delete_tag` | Manage tags (categories) |

- Quantities still go through the ledger. `create_item` records the starting quantity as an `adjust` event, and `update_item` cannot change quantities.
- Updates only change the fields given. Homebox replaces the whole entity on update, so the server reads the current entity and writes it back with the changes applied.
- `delete_location` and `delete_item` refuse while something is stored inside. The item and location tools also refuse IDs of the other kind.
- The `delete_*` tools are marked destructive. New items are found by `lookup_item` after the next catalog sync.

Its tool descriptions are templates in [`internal/service/mcp/templates/homebox`](../internal/service/mcp/templates/homebox).

## Configuration

```yaml
mcp:
  enabled: true            # HBA_MCP_ENABLED
  path: "/mcp"             # HBA_MCP_PATH
  homebox:
    enabled: false         # HBA_MCP_HOMEBOX_ENABLED
    path: "/mcp/homebox"   # HBA_MCP_HOMEBOX_PATH
```

## Security

Like the REST API, `/mcp` and `/mcp/homebox` have no authentication of their own. `/mcp` can change quantities in Homebox, and `/mcp/homebox` can create, edit and delete items, locations and tags. Only expose them on a trusted network, or put them behind a reverse proxy that handles authentication. Set `mcp.enabled: false` if you don't need the inventory server, and only enable `mcp.homebox` where that level of access is acceptable.
