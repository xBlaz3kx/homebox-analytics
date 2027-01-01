package products

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLink(t *testing.T) {
	tests := []struct {
		name    string
		records []linkRecord
		want    []group
	}{
		{"nothing shared", []linkRecord{
			{ID: 1, ProductID: "a", ProductSeq: 1, Keys: []string{"x"}},
			{ID: 2, ProductID: "b", ProductSeq: 2},
		}, []group{{"a", []int64{1}}, {"b", []int64{2}}}},
		{"joined through a third record into the oldest product", []linkRecord{
			{ID: 3, ProductID: "c", ProductSeq: 3, Keys: []string{"x", "y"}},
			{ID: 2, ProductID: "a", ProductSeq: 1, Keys: []string{"y"}},
			{ID: 1, ProductID: "b", ProductSeq: 2, Keys: []string{"x"}},
		}, []group{{"a", []int64{1, 3, 2}}}},
		{"split keeps the product with its oldest record", []linkRecord{
			{ID: 1, ProductID: "a", ProductSeq: 1, Keys: []string{"x"}},
			{ID: 2, ProductID: "a", ProductSeq: 1, Keys: []string{"y"}},
		}, []group{{"a", []int64{1}}, {"", []int64{2}}}},
		{"split and joined elsewhere", []linkRecord{
			{ID: 1, ProductID: "a", ProductSeq: 1, Keys: []string{"x"}},
			{ID: 2, ProductID: "a", ProductSeq: 1, Keys: []string{"y"}},
			{ID: 3, ProductID: "b", ProductSeq: 2, Keys: []string{"y"}},
		}, []group{{"a", []int64{1}}, {"b", []int64{2, 3}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, link(tt.records))
		})
	}
}

func TestNormalizeCodeAndLinkKey(t *testing.T) {
	// Barcodes are the same product in every store, so the vendor is dropped.
	assert.Equal(t, normalizeCode("8076800195057", "Lidl"), normalizeCode("8076800195057", "Spar"))
	assert.NotEmpty(t, normalizeCode("8076800195057", "").linkKey())

	// Store codes and weighed goods only link within one store.
	for _, code := range []string{"SKU-42", "2001234000000"} {
		assert.Empty(t, normalizeCode(code, "").linkKey(), code)
		assert.Equal(t, normalizeCode(code, "LIDL").linkKey(), normalizeCode(code, " Lidl ").linkKey(), code)
		assert.NotEqual(t, normalizeCode(code, "Lidl").linkKey(), normalizeCode(code, "Spar").linkKey(), code)
	}
	assert.Empty(t, normalizeCode(" - ", "Lidl").Value)
}

func TestCombinePrefersHomebox(t *testing.T) {
	p := combine("id", []Record{
		{Source: SourceOpenFoodFacts, Name: "Spaghetti n.5", Brand: "Barilla", Size: "500 g", Categories: []string{"pastas", "food"}},
		{Source: "lidl", Name: "BARILLA SPAG", Size: "0,5KG"},
		{Source: SourceHomebox, Name: "Spaghetti", Categories: []string{"Food"}},
	})
	assert.Equal(t, "Spaghetti", p.Name)
	assert.Equal(t, "Barilla", p.Brand)
	assert.Equal(t, "0,5KG", p.Size)
	assert.Equal(t, []string{"Food", "pastas"}, p.Categories)
	assert.Equal(t, []string{"BARILLA SPAG", "Spaghetti n.5"}, p.OtherNames())
}

func TestSearchLimits(t *testing.T) {
	l := SearchLimits{Default: 5, Max: 50}
	assert.Equal(t, 5, l.apply(0))
	assert.Equal(t, 5, l.apply(-1))
	assert.Equal(t, 20, l.apply(20))
	assert.Equal(t, 50, l.apply(51))
}
