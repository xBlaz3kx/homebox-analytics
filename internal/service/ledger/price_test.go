package ledger_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/homebox"
	"github.com/xBlaz3kx/homebox-analytics/internal/service/ledger"
	"github.com/xBlaz3kx/homebox-analytics/internal/service/ledger/mocks"
	"go.uber.org/zap"
)

func TestRecordPurchasePricedPerKg(t *testing.T) {
	d := newDeps(t, 0)
	d.tx.EXPECT().InsertEvent(mock.Anything, mock.Anything).RunAndReturn(echoEvent)
	d.inv.EXPECT().SetQuantity(mock.Anything, "item", 2.0).Return(&homebox.Entity{}, nil)
	d.tx.EXPECT().Commit(mock.Anything).Return(nil)

	// Two packs weighing 1250 g together at 8 per kg cost 10, so 5 a pack.
	ev, err := d.svc.RecordEvent(context.Background(), ledger.EventInput{
		ItemID: "item", Type: ledger.EventPurchase, Quantity: 2, Currency: " eur ",
		Measure: &ledger.Measure{Amount: 1250.0, Unit: "g", Price: new(8.0)},
	})
	require.NoError(t, err)
	assert.InDelta(t, 5, *ev.UnitPrice, 1e-9)
	assert.InDelta(t, 1.25, ev.Measure.Amount, 1e-9)
	assert.Equal(t, ledger.UnitKilogram, ev.Measure.Unit)
	assert.Equal(t, "EUR", ev.Currency)
}

func TestRecordEventRejectsInvalidPricing(t *testing.T) {
	// No expectations: invalid input must not reach the database or Homebox.
	svc, err := ledger.NewService(mocks.NewMockRepository(t), mocks.NewMockInventory(t), zap.NewNop())
	require.NoError(t, err)

	for name, in := range map[string]ledger.EventInput{
		"negative unit price":         {Type: ledger.EventPurchase, UnitPrice: new(-1.0)},
		"both prices":                 {Type: ledger.EventPurchase, UnitPrice: new(1.0), Measure: &ledger.Measure{Amount: 1.0, Unit: "kg", Price: new(1.0)}},
		"price per kg without weight": {Type: ledger.EventPurchase, Measure: &ledger.Measure{Price: new(1.0)}},
		"measure without unit":        {Type: ledger.EventPurchase, Measure: &ledger.Measure{Amount: 1.0}},
		"unknown unit":                {Type: ledger.EventPurchase, Measure: &ledger.Measure{Amount: 1.0, Unit: "stone"}},
		"zero measure":                {Type: ledger.EventPurchase, Measure: &ledger.Measure{Amount: 0.0, Unit: "kg"}},
		"measure on consumption":      {Type: ledger.EventConsume, Measure: &ledger.Measure{Amount: 1.0, Unit: "kg"}},
	} {
		t.Run(name, func(t *testing.T) {
			in.ItemID, in.Quantity = "item", 1
			_, err := svc.RecordEvent(context.Background(), in)
			assert.ErrorAs(t, err, new(*ledger.ValidationError))
		})
	}
}

func echoPurchase(_ context.Context, e ledger.Event) (*ledger.Event, error) { return &e, nil }

func TestCorrectPurchaseRollsBackOnFailure(t *testing.T) {
	begin := func(t *testing.T) (*ledger.Service, *mocks.MockTx) {
		repo, tx := mocks.NewMockRepository(t), mocks.NewMockTx(t)
		repo.EXPECT().BeginPurchase(mock.Anything, "ev").Return(tx, &ledger.Event{ID: "ev", Type: ledger.EventPurchase, Delta: 1}, nil)
		tx.EXPECT().Rollback(mock.Anything).Return(nil).Once()
		svc, err := ledger.NewService(repo, mocks.NewMockInventory(t), zap.NewNop())
		require.NoError(t, err)
		return svc, tx
	}

	t.Run("update", func(t *testing.T) {
		svc, tx := begin(t)
		tx.EXPECT().UpdatePurchase(mock.Anything, mock.Anything).Return(nil, errors.New("boom"))
		_, err := svc.CorrectPurchase(context.Background(), "ev", ledger.PurchaseCorrection{UnitPrice: new(5.0)})
		assert.ErrorContains(t, err, "update purchase")
	})

	t.Run("commit", func(t *testing.T) {
		svc, tx := begin(t)
		tx.EXPECT().UpdatePurchase(mock.Anything, mock.Anything).RunAndReturn(echoPurchase)
		tx.EXPECT().Commit(mock.Anything).Return(errors.New("conn lost"))
		_, err := svc.CorrectPurchase(context.Background(), "ev", ledger.PurchaseCorrection{UnitPrice: new(5.0)})
		assert.ErrorContains(t, err, "commit")
	})
}

func TestCorrectPurchase(t *testing.T) {
	repo := mocks.NewMockRepository(t)
	svc, err := ledger.NewService(repo, mocks.NewMockInventory(t), zap.NewNop())
	require.NoError(t, err)

	stored := ledger.Event{ID: "ev", Type: ledger.EventPurchase, Delta: 2, UnitPrice: new(50.0), Vendor: "shop"}
	tx := mocks.NewMockTx(t)
	repo.EXPECT().BeginPurchase(mock.Anything, "ev").RunAndReturn(
		func(context.Context, string) (ledger.Tx, *ledger.Event, error) {
			e := stored
			return tx, &e, nil
		})
	repo.EXPECT().BeginPurchase(mock.Anything, "missing").Return(nil, nil, ledger.ErrNotFound)
	tx.EXPECT().UpdatePurchase(mock.Anything, mock.Anything).RunAndReturn(echoPurchase).Times(3)
	tx.EXPECT().Commit(mock.Anything).Return(nil).Times(3)
	// Only the invalid correction below is rolled back.
	tx.EXPECT().Rollback(mock.Anything).Return(nil).Once()

	ev, err := svc.CorrectPurchase(context.Background(), "ev", ledger.PurchaseCorrection{UnitPrice: new(5.0)})
	require.NoError(t, err)
	assert.Equal(t, 5.0, *ev.UnitPrice)
	assert.Equal(t, "shop", ev.Vendor, "unset fields keep their value")

	// Adding the weight keeps the unit price and yields the price per kg.
	ev, err = svc.CorrectPurchase(context.Background(), "ev", ledger.PurchaseCorrection{Measure: &ledger.Measure{Amount: 4.0, Unit: "kg"}})
	require.NoError(t, err)
	assert.Equal(t, 50.0, *ev.UnitPrice)
	assert.Equal(t, 25.0, *ev.Measure.Price)

	_, err = svc.CorrectPurchase(context.Background(), "ev", ledger.PurchaseCorrection{Measure: &ledger.Measure{Price: new(1.0)}})
	assert.ErrorAs(t, err, new(*ledger.ValidationError), "a price per kg needs a weight")

	stored.Measure = &ledger.Measure{Amount: 4, Unit: "kg"}
	ev, err = svc.CorrectPurchase(context.Background(), "ev", ledger.PurchaseCorrection{Measure: &ledger.Measure{Price: new(3.0)}})
	require.NoError(t, err)
	assert.Equal(t, 6.0, *ev.UnitPrice)
	assert.Equal(t, 4.0, ev.Measure.Amount, "the recorded weight is kept")

	_, err = svc.CorrectPurchase(context.Background(), "missing", ledger.PurchaseCorrection{Vendor: new("x")})
	assert.ErrorIs(t, err, ledger.ErrNotFound)

	_, err = svc.CorrectPurchase(context.Background(), "ev", ledger.PurchaseCorrection{})
	assert.ErrorAs(t, err, new(*ledger.ValidationError))
}
