package store

import (
	"fmt"
	"strconv"
)

// fields returns the settings as text keys and values, for the settings table.
func (s Settings) fields() map[string]string {
	on := func(b bool) string { return strconv.FormatBool(b) }
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	return map[string]string{
		"port":         s.Port,
		"baud":         strconv.Itoa(s.Baud),
		"page":         s.Page,
		"margin":       f(s.Margin),
		"travel_feed":  f(s.TravelFeed),
		"draw_feed":    f(s.DrawFeed),
		"pen_down":     s.PenDown,
		"pen_up":       s.PenUp,
		"pen_dwell":    f(s.PenDwell),
		"lift_dwell":   f(s.LiftDwell),
		"optimize":     on(s.Optimize),
		"reorder":      on(s.Reorder),
		"join":         on(s.Join),
		"simplify":     on(s.Simplify),
		"sim_speed":    f(s.SimSpeed),
		"last_drawing": strconv.FormatInt(s.LastDrawing, 10),
	}
}

// apply sets one field from a key and a value of the settings table. A value
// that does not read keeps the default.
func (s *Settings) apply(key, value string) {
	readFloat := func(dst *float64) {
		if v, err := strconv.ParseFloat(value, 64); err == nil {
			*dst = v
		}
	}
	readBool := func(dst *bool) {
		if v, err := strconv.ParseBool(value); err == nil {
			*dst = v
		}
	}
	switch key {
	case "port":
		s.Port = value
	case "baud":
		if v, err := strconv.Atoi(value); err == nil && v > 0 {
			s.Baud = v
		}
	case "page":
		if value != "" {
			s.Page = value
		}
	case "margin":
		readFloat(&s.Margin)
	case "travel_feed":
		readFloat(&s.TravelFeed)
	case "draw_feed":
		readFloat(&s.DrawFeed)
	case "pen_down":
		if value != "" {
			s.PenDown = value
		}
	case "pen_up":
		if value != "" {
			s.PenUp = value
		}
	case "pen_dwell":
		readFloat(&s.PenDwell)
	case "lift_dwell":
		readFloat(&s.LiftDwell)
	case "optimize":
		readBool(&s.Optimize)
	case "reorder":
		readBool(&s.Reorder)
	case "join":
		readBool(&s.Join)
	case "simplify":
		readBool(&s.Simplify)
	case "sim_speed":
		readFloat(&s.SimSpeed)
	case "last_drawing":
		if v, err := strconv.ParseInt(value, 10, 64); err == nil {
			s.LastDrawing = v
		}
	}
}

// Describe returns a short line for the settings, for the console.
func (s Settings) Describe() string {
	return fmt.Sprintf("%s at %d baud, %s paper", s.Port, s.Baud, s.Page)
}
