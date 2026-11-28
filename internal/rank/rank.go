// Package rank contains every formula that decides ordering and score
// visibility on hlas. It is deliberately free of I/O so that each rule can be
// read, tested and audited in isolation. ALGORITHM.md documents the same
// formulas in prose; the two must stay in sync.
package rank

import (
	"math"
	"time"
)

// Epoch is the fixed reference point of the "relevant" ordering. Any fixed
// value works; it only shifts all hot values by the same constant.
const Epoch int64 = 1767225600 // 2026-01-01T00:00:00Z

// HotHalfLife is how many seconds of recency are worth one order of magnitude
// of score (12.5 h). EXPERIMENTAL: borrowed from widely published ranking
// formulas, not validated on hlas traffic.
const HotHalfLife = 45000.0

// Hot returns the "relevant" sort key. It depends only on the post's creation
// time and its *effective* score, never on the reader, so the same feed is
// shown to everyone.
//
// effectiveScore must be 0 while the score is hidden. This is what keeps the
// hidden score from leaking through feed position, and it also means a brand
// new post competes on recency alone instead of being buried before anyone
// has seen it.
func Hot(createdAt int64, effectiveScore int) float64 {
	s := float64(effectiveScore)
	order := math.Log10(math.Max(math.Abs(s), 1))
	sign := 0.0
	if s > 0 {
		sign = 1
	} else if s < 0 {
		sign = -1
	}
	return sign*order + float64(createdAt-Epoch)/HotHalfLife
}

// Threshold parameters. All EXPERIMENTAL: they are reasoned defaults, not
// values measured on this platform. See ALGORITHM.md, section 3.
const (
	ThresholdMin   = 5    // never reveal on fewer votes than this
	ThresholdMax   = 50   // never require more votes than this
	ThresholdAlpha = 0.20 // fraction of a typical post's vote count
	// MaxDailyStep bounds how far the threshold may move in one daily
	// recomputation, as a fraction of the previous value (at least 1 vote).
	MaxDailyStep = 0.20
)

// ActivityWindow describes platform activity used for the adaptive threshold.
type Activity struct {
	PlatformAgeDays int     // days since the first real (non-test) post
	Mean7           float64 // mean valid votes per post, posts from the last 7 full days
	Mean30          float64 // the same over 30 days
}

// RawThreshold maps activity to a target threshold without smoothing.
//
//	age < 7 days:   T = 5
//	7..29 days:     m = mean7
//	>= 30 days:     m = (mean7 + mean30) / 2
//	T = clamp(ceil(alpha * m), 5, 50)
//
// It is monotone non-decreasing in m and bounded on both sides.
func RawThreshold(a Activity) int {
	if a.PlatformAgeDays < 7 {
		return ThresholdMin
	}
	m := a.Mean7
	if a.PlatformAgeDays >= 30 {
		m = (a.Mean7 + a.Mean30) / 2
	}
	if math.IsNaN(m) || m < 0 {
		m = 0
	}
	return clamp(int(math.Ceil(ThresholdAlpha*m)), ThresholdMin, ThresholdMax)
}

// NextThreshold applies the daily step limit to RawThreshold. Limiting the
// step makes it expensive to swing the threshold with a burst of fake
// activity and keeps the rule predictable for users.
func NextThreshold(prev int, a Activity) int {
	target := RawThreshold(a)
	if prev < ThresholdMin {
		return target
	}
	step := int(math.Ceil(MaxDailyStep * float64(prev)))
	if step < 1 {
		step = 1
	}
	return clamp(clamp(target, prev-step, prev+step), ThresholdMin, ThresholdMax)
}

// RevealMinAge: only votes from browser identities at least this old count
// towards revealing a hidden score. EXPERIMENTAL value. It does not stop a
// patient attacker, it makes forcing a reveal require identities minted in
// advance, which per-network limits keep scarce.
const RevealMinAge = 3600 // seconds

// Revealed reports whether a post with the given number of valid votes
// reaches the threshold. Callers must also keep already revealed posts
// revealed (monotonic visibility); this function only answers "now?".
func Revealed(totalVotes, threshold int) bool {
	return totalVotes >= threshold
}

// Period returns the lower time bound for the "best of" feeds.
func Period(name string, now time.Time) (int64, bool) {
	switch name {
	case "den":
		return now.Add(-24 * time.Hour).Unix(), true
	case "tyden":
		return now.Add(-7 * 24 * time.Hour).Unix(), true
	case "mesic":
		return now.Add(-30 * 24 * time.Hour).Unix(), true
	}
	return 0, false
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
