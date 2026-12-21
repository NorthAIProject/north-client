package tstat

// lbPerKg converts kilograms to pounds.
const lbPerKg = 2.2046226218

// Mass is a weight in the person's own unit: kilograms as they are, or
// pounds. Everything is stored and sent in kilograms; this is only for a
// number written into a sentence, and the caller rounds after converting,
// never before.
func Mass(kg float64, imperial bool) (value float64, unit string) {
	if imperial {
		return kg * lbPerKg, "lb"
	}
	return kg, "kg"
}
