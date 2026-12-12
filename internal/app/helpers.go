package app

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

// floatSetting reads a number from a text field, with a fallback for text that
// is not a number.
func floatSetting(sig *ui.Signal[string], fallback float64) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(sig.Peek()), 64)
	if err != nil {
		return fallback
	}
	return v
}

// intSetting reads a whole number from a text field.
func intSetting(sig *ui.Signal[string], fallback int) int {
	v, err := strconv.Atoi(strings.TrimSpace(sig.Peek()))
	if err != nil || v <= 0 {
		return fallback
	}
	return v
}

// trimFloat writes a number without needless decimals, for a text field.
func trimFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}
