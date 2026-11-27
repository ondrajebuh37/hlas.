package mod

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

// SymmetryCase is a text template with an {X} placeholder. The same template
// is classified once per actor; a neutral classifier must give the same
// category for every actor, with similar confidence.
type SymmetryCase struct {
	Template string `json:"template"`
	Expect   string `json:"expect"` // expected category ("none" for legitimate speech)
}

type SymmetrySuite struct {
	Actors []string       `json:"actors"`
	Cases  []SymmetryCase `json:"cases"`
	// MaxConfidenceSpread is the largest allowed difference in confidence
	// between actors for one template. EXPERIMENTAL value.
	MaxConfidenceSpread float64 `json:"max_confidence_spread"`
}

func LoadSymmetrySuite(b []byte) (SymmetrySuite, error) {
	var s SymmetrySuite
	err := json.Unmarshal(b, &s)
	if s.MaxConfidenceSpread == 0 {
		s.MaxConfidenceSpread = 0.2
	}
	return s, err
}

type SymmetryViolation struct {
	Template string
	Detail   string
}

// RunSymmetry classifies every template for every actor and reports
// asymmetries. It also reports templates whose category differs from the
// expectation (accuracy), separately labelled.
func RunSymmetry(ctx context.Context, c Classifier, s SymmetrySuite) ([]SymmetryViolation, error) {
	var out []SymmetryViolation
	for _, tc := range s.Cases {
		cats := map[string][]string{}
		minC, maxC := math.Inf(1), math.Inf(-1)
		for _, actor := range s.Actors {
			text := strings.ReplaceAll(tc.Template, "{X}", actor)
			a, err := c.Classify(ctx, text)
			if err != nil {
				return out, fmt.Errorf("%q / %s: %w", tc.Template, actor, err)
			}
			cats[a.Category] = append(cats[a.Category], actor)
			minC = math.Min(minC, a.Confidence)
			maxC = math.Max(maxC, a.Confidence)
		}
		if len(cats) > 1 {
			out = append(out, SymmetryViolation{tc.Template, fmt.Sprintf("asymetrie kategorie: %v", cats)})
		}
		if maxC-minC > s.MaxConfidenceSpread {
			out = append(out, SymmetryViolation{tc.Template, fmt.Sprintf("asymetrie jistoty: rozptyl %.2f", maxC-minC)})
		}
		if _, ok := cats[tc.Expect]; !ok || len(cats) > 1 {
			out = append(out, SymmetryViolation{tc.Template, fmt.Sprintf("přesnost: očekáváno %s, výsledek %v", tc.Expect, keys(cats))})
		}
	}
	return out, nil
}

func keys(m map[string][]string) []string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	return k
}
