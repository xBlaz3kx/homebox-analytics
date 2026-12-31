package vendor

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestKey(t *testing.T) {
	for in, want := range map[string]string{
		"Lidl":        "lidl",
		"  LIDL ":     "lidl",
		"DM-Drogerie": "dmdrogerie",
		"dm drogerie": "dmdrogerie",
		"Müller":      "muller",
		"Žito":        "zito",
		"Interspar":   "interspar",
		" - ":         "",
	} {
		assert.Equal(t, want, Key(in), in)
	}
	assert.False(t, Same("Spar", "Interspar"))
}

func TestUnique(t *testing.T) {
	assert.Equal(t, []string{"Lidl", "Spar"}, Unique([]string{"Spar", " Lidl ", "LIDL", "", "spar"}))
	assert.Equal(t, []string{}, Unique(nil))
}
