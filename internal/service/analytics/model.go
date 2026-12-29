package analytics

import (
	"slices"
	"time"
)

type Interval string

const (
	IntervalDay     Interval = "day"
	IntervalWeek    Interval = "week"
	IntervalMonth   Interval = "month"
	IntervalQuarter Interval = "quarter"
	IntervalYear    Interval = "year"
)

type Metric string

const (
	MetricPurchased Metric = "purchased"
	MetricConsumed  Metric = "consumed"
	MetricSpend     Metric = "spend"
	MetricQuantity  Metric = "quantity"
	MetricEvents    Metric = "events"
	// MetricPrice is the average price paid per item, per unit, kg or litre.
	MetricPrice Metric = "price"
	// MetricPriceIndex is the price level relative to the start of the chart (100), which unlike a
	// price can be combined across items.
	MetricPriceIndex Metric = "price_index"
)

// Metrics lists all metrics.
var Metrics = []Metric{MetricConsumed, MetricPurchased, MetricSpend, MetricQuantity, MetricEvents, MetricPrice, MetricPriceIndex}

func (m Metric) isPrice() bool { return m == MetricPrice || m == MetricPriceIndex }

type GroupBy string

const (
	GroupByItem     GroupBy = "item"
	GroupByCategory GroupBy = "category"
	GroupByTotal    GroupBy = "total"
)

// AllCategories selects every Homebox tag when passed as the only category.
const AllCategories = "all"

// UncategorizedKey groups items without a matching category.
const UncategorizedKey = "uncategorized"

const maxBuckets = 2000

// ValidationError marks invalid query input.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// Query selects items (directly and/or via categories) and how to aggregate their events.
type Query struct {
	Items      []string  `json:"items"`
	Categories []string  `json:"categories"`
	GroupBy    GroupBy   `json:"group_by"`
	Metric     Metric    `json:"metric"`
	Interval   Interval  `json:"interval"`
	From       time.Time `json:"from"`
	To         time.Time `json:"to"`
	// Timezone used for bucket boundaries (IANA name), default UTC.
	Timezone string `json:"timezone"`
	// Currency of the price metrics, default the configured one.
	Currency string `json:"currency"`
}

func (q Query) allCategories() bool {
	return slices.Contains(q.Categories, AllCategories)
}

type Point struct {
	T time.Time `json:"t"`
	V float64   `json:"v"`
	// Carried marks a price repeated from an earlier bucket because nothing was bought in this one.
	Carried bool `json:"carried,omitempty"`
}

type SeriesKind string

const (
	KindItem     SeriesKind = "item"
	KindCategory SeriesKind = "category"
	KindTotal    SeriesKind = "total"
)

type Series struct {
	Key  string     `json:"key"`
	Kind SeriesKind `json:"kind"`
	Name string     `json:"name"`
	// Unit is what a price is per: "kg", "l", or "unit" as counted in Homebox. Only set for prices.
	Unit   string  `json:"unit,omitempty"`
	Points []Point `json:"points"`
}

type Chart struct {
	Interval Interval  `json:"interval"`
	Metric   Metric    `json:"metric"`
	GroupBy  GroupBy   `json:"group_by"`
	From     time.Time `json:"from"`
	To       time.Time `json:"to"`
	Timezone string    `json:"timezone"`
	// Currency and Skipped are only set for the price metrics.
	Currency string   `json:"currency,omitempty"`
	Skipped  *Skipped `json:"skipped,omitempty"`
	Series   []Series `json:"series"`
}
