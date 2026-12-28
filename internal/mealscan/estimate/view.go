package estimate

// View is an estimate as /api/v1 returns it, in a proposed meal on the coach's
// approval card and as the answer to a photo scan.
type View struct {
	Name       string     `json:"name"`
	Items      []ItemView `json:"items"`
	Totals     Totals     `json:"totals"`
	Confidence string     `json:"confidence"`
	Notes      string     `json:"notes,omitempty"`
}

// ItemView is one food. Calories are derived; a client that changes the grams
// scales the rest and sends the item back.
type ItemView struct {
	Name     string  `json:"name"`
	Grams    float64 `json:"grams"`
	Calories float64 `json:"calories"`
	ProteinG float64 `json:"proteinG"`
	CarbG    float64 `json:"carbG"`
	FatG     float64 `json:"fatG"`
	AlcoholG float64 `json:"alcoholG,omitempty"`
}

// Totals has the same fields as the food log's macros.
type Totals struct {
	Calories float64 `json:"calories"`
	ProteinG float64 `json:"proteinG"`
	FatG     float64 `json:"fatG"`
	CarbG    float64 `json:"carbG"`
}

// Project is the estimate for a client.
func (e Estimate) Project() View {
	out := View{
		Name: e.Name, Confidence: e.Confidence, Notes: e.Notes,
		Totals: Totals(e.Total()), Items: make([]ItemView, 0, len(e.Items)),
	}
	for _, item := range e.Items {
		out.Items = append(out.Items, ItemView{
			Name: item.Name, Grams: item.Grams, Calories: item.Macros().Calories,
			ProteinG: item.ProteinG, CarbG: item.CarbG, FatG: item.FatG, AlcoholG: item.AlcoholG,
		})
	}
	return out
}

// Item is what the client sent back. The calories it carries are ignored.
func (v ItemView) Item() Item {
	return Item{Name: v.Name, Grams: v.Grams, ProteinG: v.ProteinG, CarbG: v.CarbG, FatG: v.FatG, AlcoholG: v.AlcoholG}
}
