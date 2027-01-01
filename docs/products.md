# Product search

A second service, `homebox-products`, that finds products by barcode, store code, name, brand or a receipt line. It covers products you own and ones you don't, from several sources at once. It runs next to the analytics service, which doesn't depend on it.

## Sources

| Source | How products get in |
|---|---|
| `homebox` | Every item that isn't archived, read on startup and then every `sync.interval` |
| `openfoodfacts` | One at a time, when a barcode is searched that no source has |
| any other name | Supplied over the API, e.g. a store's catalog from a script or an n8n flow |

```bash
curl -X POST localhost:8082/api/v1/sources/lidl/products -d '{"products": [
  {"external_id": "77", "name": "BARILLA SPAG 0,5KG", "size": "500 g",
   "codes": [{"value": "8076800195057"}, {"value": "art-77", "vendor": "Lidl"}]}]}'
```

`external_id` is the source's own ID. Sending it again replaces that record. A call takes up to 500 products and saves all of them or none.

`POST /api/v1/sync` starts reading Homebox right away, and `?source=` limits it to the given sources. Each source syncs in the background, in parallel with the others. The results are in the log. Supplied sources and Open Food Facts have nothing to sync, so naming them is an error.

## Linking

Each source keeps its own record. Records that share a code are linked into one product, which is what a search returns:

- **Barcodes** (EAN, UPC, GTIN) link across all sources.
- **Store codes**, and barcodes for goods weighed in the store, link only when both records name the same vendor. In Homebox the vendor is "purchased from".
- **Names never link records**, because similar names are often different products. To link a Homebox item, give it the barcode.

Links follow the codes: when a barcode is added, changed or removed, products are joined or split on the next write or sync. A joined product keeps the older ID.

A product's name, brand and size come from Homebox first, then supplied sources, then Open Food Facts. `records` lists what each source says, and a record from `homebox` has the item's ID as `external_id`.

## Searching

`GET /api/v1/products/search?code=&vendor=&q=&source=&limit=`

1. With `code`, products that have the code are returned as an `exact` match.
2. An unknown barcode is looked up in Open Food Facts, including its databases for cosmetics, pet food and other products. A hit is saved as a new product.
3. Otherwise `q` is matched against the names, brand, size, categories and description, by meaning and by words, as a `hybrid` match. Without `q`, a store code is used as the text. A barcode isn't.

`confident` is true when the first product can be used without asking anyone. `source` limits the search to products that any of the given sources has, e.g. `source=homebox,lidl`. With `source=homebox` only products you own are returned. Open Food Facts is then asked only if `openfoodfacts` is one of the sources.

The full contract is in [`api/products.openapi.yaml`](../api/products.openapi.yaml).

## Open Food Facts

Searching an unknown barcode sends it to `world.openfoodfacts.org`. Set `HBP_OPENFOODFACTS_ENABLED=false` to turn that off. They ask for a contact address, which you can set with `HBP_OPENFOODFACTS_CONTACT`.

Their limit is 15 lookups per minute, so the service slows down and then skips lookups before reaching it. Barcodes they don't know are asked again after a day. The data is made by volunteers and licensed under the [ODbL](https://opendatacommons.org/licenses/odbl/1-0/).

## Storage

Postgres holds the records. Qdrant holds only the search index, which can be deleted and is rebuilt on the next start. The service can use the analytics service's database, since the tables don't overlap.

## Running it

Add `products` to `COMPOSE_PROFILES` in the production `.env`, or start it in development with `docker compose --profile products up -d`. It listens on port 8082. Settings are in [`config/products.config.yaml`](../config/products.config.yaml), and env vars start with `HBP_`.

Like the analytics API it has no authentication, so expose it only on a trusted network.
