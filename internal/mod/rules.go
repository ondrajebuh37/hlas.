// Package mod holds the moderation rules, the report-priority formula, the
// optional AI pre-classifier and the e-mail notifier. Nothing in this package
// can remove content: removal is only ever performed by a human moderator
// through the admin interface.
package mod

import "math"

// Category is a report category. Disagreement is intentionally not one.
type Category struct {
	ID       string
	Label    string
	Rule     string // rule ID in Rules
	Severity int    // 0-100, drives review priority, never the outcome
}

// Severe categories trigger an immediate e-mail and can be reviewed on a
// single report.
const SevereThreshold = 80

var Categories = []Category{
	{"spam", "Spam", "P1", 20},
	{"fraud", "Podvod", "P2", 60},
	{"threat", "Výhrůžky", "P3", 90},
	{"violence", "Podněcování k násilí", "P4", 100},
	{"privacy", "Zveřejnění soukromých údajů", "P5", 80},
	{"copyright", "Porušení autorských práv", "P6", 40},
	{"illegal", "Jiný potenciálně nezákonný obsah", "P7", 50},
}

// Rule is one public platform rule.
type Rule struct {
	ID    string
	Title string
	Text  string
}

var Rules = []Rule{
	{"P1", "Spam a manipulace", "Hromadné nevyžádané sdělení, opakovaná reklama, automatizované publikování a umělé ovlivňování hlasování."},
	{"P2", "Podvody", "Obsah, jehož cílem je vylákat peníze, osobní údaje nebo přístupové údaje pod falešnou záminkou."},
	{"P3", "Výhrůžky", "Vyhrožování újmou na zdraví, životě, majetku nebo jinou vážnou újmou konkrétní osobě či skupině."},
	{"P4", "Podněcování k násilí", "Výzvy k násilí a podněcování k trestné činnosti, včetně podněcování k nenávisti, které je trestné podle českého práva."},
	{"P5", "Soukromé údaje", "Zveřejnění adresy, telefonu, rodného čísla, dokladů, zdravotních údajů a podobných informací o osobě bez jejího souhlasu."},
	{"P6", "Autorská práva", "Zveřejnění díla v rozsahu, který porušuje autorská práva. Citace v přiměřeném rozsahu je dovolena."},
	{"P7", "Jiný nezákonný obsah", "Jiný obsah, který je v rozporu s právními předpisy České republiky nebo EU."},
}

// CategoryByID returns the category or false.
func CategoryByID(id string) (Category, bool) {
	for _, c := range Categories {
		if c.ID == id {
			return c, true
		}
	}
	return Category{}, false
}

// RuleByID returns the rule or false.
func RuleByID(id string) (Rule, bool) {
	for _, r := range Rules {
		if r.ID == id {
			return r, true
		}
	}
	return Rule{}, false
}

// AgeTier buckets the age of a browser identity. Only the bucket is stored
// (see migration comment on reports.reporter_tier).
func AgeTier(tokenAgeSeconds int64) int {
	switch {
	case tokenAgeSeconds >= 24*3600:
		return 2
	case tokenAgeSeconds >= 3600:
		return 1
	}
	return 0
}

// ReporterWeight discounts reports from very new browser identities. Fresh
// identities are cheap to create, so they are the main tool of coordinated
// reporting. The weight only influences queue order, never the decision.
func ReporterWeight(tier int) float64 {
	switch tier {
	case 2:
		return 1
	case 1:
		return 0.5
	}
	return 0.25
}

// EffectiveSeverity scales a category's severity by the summed weight of
// the reporters who chose it, between 60 % (one brand-new identity) and
// 100 % (weight ≥ 1, e.g. one identity older than a day). This keeps a
// single credible severe report at the top of the queue while a burst of
// fresh identities cannot claim "violence" to jump it and trigger e-mails.
func EffectiveSeverity(severity int, weight float64) int {
	f := math.Min(1, math.Max(0.6, weight))
	return int(math.Round(float64(severity) * f))
}

// Burst detection: this many reports on one case within BurstWindow seconds
// marks the case as possibly coordinated.
const (
	BurstCount  = 10
	BurstWindow = 600
)

// PriorityInput is everything the priority formula may look at. It contains
// no information about the content's opinion, author or topic.
type PriorityInput struct {
	Severity     int
	Weight       float64 // sum of ReporterWeight over distinct reporters
	Coordination bool
	PriorKeep    bool // the same content was already reviewed and kept
	AIRaise      bool // AI suggested high priority with confidence >= 0.7
}

// Priority computes review priority (higher = sooner).
//
//	priority = severity + countBonus + aiBonus
//	countBonus = min(30, floor(10*log2(1+weight)))   normally
//	           = min(10, ...)                         when coordination is suspected
//	           = 0                                    when already reviewed and kept
//	aiBonus    = 10 when AIRaise, otherwise 0 (AI can only raise, never lower)
//
// Severity alone is enough to put a single severe report at the top.
func Priority(in PriorityInput) int {
	bonus := int(math.Floor(10 * math.Log2(1+math.Max(in.Weight, 0))))
	limit := 30
	if in.Coordination {
		limit = 10
	}
	if in.PriorKeep {
		limit = 0
	}
	if bonus > limit {
		bonus = limit
	}
	p := in.Severity + bonus
	if in.AIRaise {
		p += 10
	}
	return p
}
