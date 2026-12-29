package analytics

import "time"

// RecapQuery selects the year to recap.
type RecapQuery struct {
	// Year defaults to the current year in December and to the previous one otherwise.
	Year int
	// Timezone decides when the year starts and ends (IANA name), default UTC.
	Timezone string
	// Limit is the length of the top lists, default 5.
	Limit int
}

// Recap summarizes a calendar year.
type Recap struct {
	Year int       `json:"year"`
	From time.Time `json:"from"`
	// To is the end of the year, or now if it isn't over.
	To       time.Time `json:"to"`
	Timezone string    `json:"timezone"`
	Complete bool      `json:"complete"`
	// TrackedFrom is the first recorded event. Consumption and purchases before it are unknown.
	TrackedFrom *time.Time `json:"tracked_from,omitempty"`
	// Compared is missing when there is no history of the previous year. Without it, only the
	// number of new items has a trend.
	Compared    *Compared   `json:"compared,omitempty"`
	NewItems    NewItems    `json:"new_items"`
	Consumption Consumption `json:"consumption"`
	Purchases   Purchased   `json:"purchases"`
	// Spend has one entry per currency, the default one first.
	Spend []Spend `json:"spend"`
}

// Compared are the matching parts of both years that trends are based on. They start later than
// the year when the previous year was only partly tracked.
type Compared struct {
	From         time.Time `json:"from"`
	To           time.Time `json:"to"`
	PreviousFrom time.Time `json:"previous_from"`
	PreviousTo   time.Time `json:"previous_to"`
}

type Movement string

const (
	MovementUp   Movement = "up"
	MovementDown Movement = "down"
	MovementSame Movement = "same"
	// MovementNew marks entries that weren't in last year's top list.
	MovementNew Movement = "new"
)

// Trend compares a value with the previous year, over the compared periods.
type Trend struct {
	Current  float64 `json:"current"`
	Previous float64 `json:"previous"`
	Change   float64 `json:"change"`
	// ChangePercent is missing when there was nothing in the previous year.
	ChangePercent *float64 `json:"change_percent,omitempty"`
	// The ranks and movement are only set in top lists. A missing rank means no value.
	Rank         int      `json:"rank,omitempty"`
	PreviousRank int      `json:"previous_rank,omitempty"`
	Movement     Movement `json:"movement,omitempty"`
}

// Subject is an item or a category. ID is "uncategorized" for items without a tag.
type Subject struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Deleted items are no longer in Homebox, so their name is unknown.
	Deleted bool `json:"deleted,omitempty"`
}

type NewItems struct {
	Count int   `json:"count"`
	Trend Trend `json:"trend"`
	// Categories lists every category with new items. An item counts in each of its categories.
	Categories []CategoryCount `json:"categories"`
}

type CategoryCount struct {
	Subject
	Count int `json:"count"`
}

type Purchased struct {
	Count int `json:"count"`
	// Unpriced purchases have no price, so they are missing from the spend.
	Unpriced int `json:"unpriced"`
}

type Consumption struct {
	// Items is the number of different items used.
	Items int `json:"items"`
	// Times is the number of times something was used.
	Times int    `json:"times"`
	Top   []Used `json:"top"`
	// ByCategory has the most used item of every category.
	ByCategory []CategoryUsed `json:"by_category"`
	Movers     *Movers        `json:"movers,omitempty"`
}

type Used struct {
	Subject
	// Quantity includes stock found missing in stock-takes, which Times doesn't.
	Quantity float64 `json:"quantity"`
	Times    int     `json:"times"`
	Trend    *Trend  `json:"trend,omitempty"`
}

type CategoryUsed struct {
	Subject
	TopItem Used `json:"top_item"`
}

// Spend is the money spent in one currency.
type Spend struct {
	Currency string `json:"currency"`
	Amount
	Trend         *Trend       `json:"trend,omitempty"`
	TopItems      []SpendEntry `json:"top_items"`
	TopCategories []SpendEntry `json:"top_categories"`
	// ByCategory has the most expensive item of every category.
	ByCategory []CategorySpend `json:"by_category"`
	// CategoryMovers are the categories whose spend rose and fell most.
	CategoryMovers *Movers      `json:"category_movers,omitempty"`
	Months         []MonthSpend `json:"months"`
	BusiestMonth   string       `json:"busiest_month"`
}

// Amount is split by where the price came from.
type Amount struct {
	Total float64 `json:"total"`
	// Logged is from recorded purchases.
	Logged float64 `json:"logged"`
	// Homebox is from the purchase price of items added without a recorded purchase.
	Homebox float64 `json:"homebox"`
}

type SpendEntry struct {
	Subject
	Amount
	// SharePercent is the share of the total in this currency.
	SharePercent float64 `json:"share_percent"`
	Trend        *Trend  `json:"trend,omitempty"`
}

type CategorySpend struct {
	Subject
	TopItem SpendEntry `json:"top_item"`
}

type MonthSpend struct {
	// Month is YYYY-MM.
	Month string  `json:"month"`
	Total float64 `json:"total"`
	// Previous is the same month last year, missing if it wasn't fully tracked.
	Previous *float64 `json:"previous,omitempty"`
}

// Movers are the biggest changes compared with last year; either is missing if nothing moved that way.
type Movers struct {
	Up   *Mover `json:"up,omitempty"`
	Down *Mover `json:"down,omitempty"`
}

type Mover struct {
	Subject
	Trend Trend `json:"trend"`
}
