package analytics

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func at(vendor string, p Purchase) Purchase {
	p.Vendor = vendor
	return p
}

func TestVendorPrices(t *testing.T) {
	svc := priceService(
		at("Lidl", buy("coffee", day(1, 1).AddDate(-1, 0, 0), 1, 1)), // before the range
		at("LIDL", buy("coffee", day(1, 5), 1, 10)),
		at("Spar", buy("coffee", day(2, 5), 2, 12)),
		at("Lidl ", buy("coffee", day(3, 5), 3, 6)),
		buy("coffee", day(3, 6), 1, 99),
		// The Spar tray costs more but is cheaper per kg.
		at("Lidl", weigh("meat", day(2, 1), 1, 0.5, 10)),
		at("Spar", weigh("meat", day(2, 2), 1, 1, 8)),
		at("Hofer", buy("meat", day(2, 3), 1, 6)),
		at("Spar", buy("tea", day(3, 1), 1, 5)),
	)

	res, err := svc.VendorPrices(context.Background(), VendorPricesQuery{From: day(1, 1)})
	require.NoError(t, err)
	assert.Equal(t, "EUR", res.Currency)
	assert.Equal(t, &Skipped{NoVendor: 1, OtherUnit: 1}, res.Skipped)
	require.Len(t, res.Items, 3)

	coffee := res.Items[0]
	assert.Equal(t, "Coffee", coffee.Name, "biggest difference first")
	require.Len(t, coffee.Vendors, 2, "spellings of a vendor are merged")
	assert.Equal(t, "Lidl", coffee.Vendors[0].Vendor)
	assert.Equal(t, 7.0, coffee.Vendors[0].Average, "weighted by quantity")
	assert.Equal(t, 2, coffee.Vendors[0].Purchases)
	assert.Equal(t, 6.0, coffee.Vendors[0].Latest.Price)
	assert.Zero(t, coffee.Vendors[0].AbovePercent)
	assert.Equal(t, 71.43, coffee.Vendors[1].AbovePercent)

	meat := res.Items[1]
	assert.Equal(t, "kg", meat.Unit)
	assert.Equal(t, "Spar", meat.Vendors[0].Vendor)
	assert.Equal(t, 25.0, meat.Vendors[1].AbovePercent)

	assert.Equal(t, "Tea", res.Items[2].Name, "nothing to compare with")
	require.Len(t, res.Items[2].Vendors, 1)

	res, err = svc.VendorPrices(context.Background(), VendorPricesQuery{From: day(1, 1), Items: []string{"meat"}, Limit: 1})
	require.NoError(t, err)
	require.Len(t, res.Items, 1)
	assert.Equal(t, "meat", res.Items[0].ItemID)
}
