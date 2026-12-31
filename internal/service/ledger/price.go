package ledger

import (
	"math"
	"strings"
)

// Base units measures are stored in.
const (
	UnitKilogram = "kg"
	UnitLitre    = "l"
)

// measureUnits maps accepted units to their base unit and the number of them in one base unit.
var measureUnits = map[string]struct {
	base string
	per  float64
}{
	"kg":  {UnitKilogram, 1},
	"dag": {UnitKilogram, 100},
	"g":   {UnitKilogram, 1000},
	"l":   {UnitLitre, 1},
	"dl":  {UnitLitre, 10},
	"cl":  {UnitLitre, 100},
	"ml":  {UnitLitre, 1000},
}

// Measure is the weight or volume of a purchase, for prices per kg or litre.
type Measure struct {
	// Amount is the total for the whole purchase. Recorded events have it in kg or l.
	Amount float64 `json:"amount"`
	Unit   string  `json:"unit"`
	// Price is the price per kg or litre, whatever the unit of the amount. It is not stored but
	// derived from the unit price.
	Price *float64 `json:"price,omitempty"`
}

// PurchaseCorrection changes how a recorded purchase was priced; unset fields keep their value. A
// measure with only a price keeps the recorded amount.
type PurchaseCorrection struct {
	UnitPrice *float64 `json:"unit_price,omitempty"`
	Measure   *Measure `json:"measure,omitempty"`
	Currency  *string  `json:"currency,omitempty"`
	Vendor    *string  `json:"vendor,omitempty"`
}

// setPrice validates and sets the price of the purchase e, converting the measure to its base unit
// and a price per kg or litre to a unit price. Nil arguments leave e as it is.
func (e *Event) setPrice(unitPrice *float64, m *Measure) error {
	if unitPrice != nil && *unitPrice < 0 {
		return &ValidationError{"unit_price must not be negative"}
	}
	if m != nil {
		if m.Price != nil && *m.Price < 0 {
			return &ValidationError{"measure.price must not be negative"}
		}
		if unitPrice != nil && m.Price != nil {
			return &ValidationError{"set either unit_price or measure.price, not both"}
		}
		if err := e.setMeasure(*m); err != nil {
			return err
		}
	}

	switch {
	case unitPrice != nil:
		e.UnitPrice = unitPrice
	case m != nil && m.Price != nil:
		price := *m.Price * e.Measure.Amount / e.Delta
		e.UnitPrice = &price
	}
	e.deriveMeasurePrice()
	return nil
}

func (e *Event) setMeasure(m Measure) error {
	if m.Amount == 0 && m.Unit == "" && m.Price != nil && e.Measure != nil {
		return nil
	}
	if m.Amount <= 0 {
		return &ValidationError{"measure.amount must be positive"}
	}
	unit, ok := measureUnits[strings.ToLower(strings.TrimSpace(m.Unit))]
	if !ok {
		return &ValidationError{"measure.unit must be one of kg, dag, g, l, dl, cl, ml"}
	}
	e.Measure = &Measure{Amount: m.Amount / unit.per, Unit: unit.base}
	return nil
}

func (e *Event) deriveMeasurePrice() {
	if e.Measure == nil {
		return
	}
	e.Measure.Price = nil
	if e.UnitPrice != nil {
		// Rounding hides the noise of converting to a unit price and back.
		price := math.Round(*e.UnitPrice*e.Delta/e.Measure.Amount*1e6) / 1e6
		e.Measure.Price = &price
	}
}

// storedMeasure is the measure as saved in the database, without the derived price.
func (e *Event) storedMeasure() *Measure {
	if e.Measure == nil {
		return nil
	}
	return &Measure{Amount: e.Measure.Amount, Unit: e.Measure.Unit}
}

func normalizeCurrency(c string) string { return strings.ToUpper(strings.TrimSpace(c)) }
