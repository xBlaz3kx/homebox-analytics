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

// Pricing is what was paid for a purchase. Nil or empty fields are unset.
type Pricing struct {
	// UnitPrice is the price of one unit as the item is counted in Homebox.
	UnitPrice *float64 `json:"unit_price,omitempty"`
	// Measure is the total weight or volume of the purchase, in MeasureUnit.
	Measure     *float64 `json:"measure,omitempty"`
	MeasureUnit string   `json:"measure_unit,omitempty"`
	// MeasurePrice is the price per kg or litre. It needs a measure and replaces UnitPrice.
	MeasurePrice *float64 `json:"measure_price,omitempty"`
}

func (p Pricing) empty() bool {
	return p.UnitPrice == nil && p.Measure == nil && p.MeasureUnit == "" && p.MeasurePrice == nil
}

// PurchaseCorrection changes how a recorded purchase was priced; unset fields keep their value.
type PurchaseCorrection struct {
	Pricing
	Currency *string `json:"currency,omitempty"`
	Vendor   *string `json:"vendor,omitempty"`
}

// apply validates p and sets it on the purchase e, converting the measure to its base unit and a
// price per kg or litre to a unit price.
func (p Pricing) apply(e *Event) error {
	if p.UnitPrice != nil && p.MeasurePrice != nil {
		return &ValidationError{"set either unit_price or measure_price, not both"}
	}
	for name, v := range map[string]*float64{"unit_price": p.UnitPrice, "measure_price": p.MeasurePrice} {
		if v != nil && *v < 0 {
			return &ValidationError{name + " must not be negative"}
		}
	}

	if (p.Measure == nil) != (p.MeasureUnit == "") {
		return &ValidationError{"measure and measure_unit must be set together"}
	}
	if p.Measure != nil {
		if *p.Measure <= 0 {
			return &ValidationError{"measure must be positive"}
		}
		unit, ok := measureUnits[strings.ToLower(strings.TrimSpace(p.MeasureUnit))]
		if !ok {
			return &ValidationError{"measure_unit must be one of kg, dag, g, l, dl, cl, ml"}
		}
		measure := *p.Measure / unit.per
		e.Measure, e.MeasureUnit = &measure, unit.base
	}

	switch {
	case p.UnitPrice != nil:
		e.UnitPrice = p.UnitPrice
	case p.MeasurePrice != nil:
		if e.Measure == nil {
			return &ValidationError{"measure_price needs the weight or volume in measure and measure_unit"}
		}
		price := *p.MeasurePrice * *e.Measure / e.Delta
		e.UnitPrice = &price
	}
	e.setMeasurePrice()
	return nil
}

// setMeasurePrice derives the price per kg or litre; it is not stored.
func (e *Event) setMeasurePrice() {
	e.MeasurePrice = nil
	if e.UnitPrice == nil || e.Measure == nil {
		return
	}
	// Rounding hides the noise of converting to a unit price and back.
	price := math.Round(*e.UnitPrice*e.Delta / *e.Measure * 1e6) / 1e6
	e.MeasurePrice = &price
}

func normalizeCurrency(c string) string { return strings.ToUpper(strings.TrimSpace(c)) }
