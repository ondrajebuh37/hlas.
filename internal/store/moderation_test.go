package store

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/hlas-cz/hlas/internal/mod"
)

func report(t *testing.T, s *Store, target int64, cat, who string, age int64) ReportOutcome {
	t.Helper()
	o, err := s.Report(NewReport{TargetType: "post", TargetID: target, Category: cat, ReporterKey: key(who), ReporterTier: mod.AgeTier(age)})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestReportGroupingDedupeAndNoAutoRemoval(t *testing.T) {
	s, _ := newStore(t)
	id := mkPost(t, s, "x")
	o1 := report(t, s, id, "spam", "r1", 1e6)
	if !o1.NewCase || o1.Severe {
		t.Fatalf("%+v", o1)
	}
	o2 := report(t, s, id, "spam", "r2", 1e6)
	if o2.CaseID != o1.CaseID || o2.NewCase {
		t.Fatal("not grouped")
	}
	o3 := report(t, s, id, "spam", "r1", 1e6)
	if !o3.Duplicate {
		t.Fatal("dedupe")
	}
	c, _ := s.GetCase(o1.CaseID)
	if c.ReportCount != 2 {
		t.Fatalf("count %d", c.ReportCount)
	}
	// 200 more reports: content stays visible
	for i := 0; i < 200; i++ {
		report(t, s, id, "spam", fmt.Sprint("m", i), 1e6)
	}
	if p, _ := s.GetPost(id); p.Status != "visible" {
		t.Fatal("reports removed content automatically")
	}
}

func TestSingleSevereReportTopPriority(t *testing.T) {
	s, _ := newStore(t)
	a := mkPost(t, s, "a")
	b := mkPost(t, s, "b")
	o := report(t, s, a, "violence", "r", 2*86400) // identity older than a day
	if !o.Severe {
		t.Fatal("violence from a credible reporter should be severe")
	}
	for i := 0; i < 50; i++ {
		report(t, s, b, "spam", fmt.Sprint("s", i), 1e6)
	}
	q, _ := s.Queue("open", 10)
	if len(q) != 2 || q[0].TargetID != a {
		t.Fatal("single severe report must outrank 50 spam reports")
	}
}

func TestCoordinatedReportingFlag(t *testing.T) {
	s, _ := newStore(t)
	id := mkPost(t, s, "nepopulární názor")
	var o ReportOutcome
	for i := 0; i < 12; i++ {
		o = report(t, s, id, "illegal", fmt.Sprint("fresh", i), 60)
	}
	c, _ := s.GetCase(o.CaseID)
	if !c.Coordination {
		t.Fatal("burst not flagged")
	}
	// fresh tokens weight 0.25 each; capped bonus 10 under coordination
	if c.Priority > 50+10 {
		t.Fatalf("priority not capped: %d", c.Priority)
	}
}

func TestDecisionAppealSeparationOfDuties(t *testing.T) {
	s, c := newStore(t)
	m1, _ := s.CreateModerator("m1", "x", "x", "moderator")
	m2, _ := s.CreateModerator("m2", "x", "x", "moderator")
	id := mkPost(t, s, "x")
	o := report(t, s, id, "spam", "r", 1e6)
	if err := s.Decide(o.CaseID, m1, "remove", "", "bez pravidla"); !errors.Is(err, ErrState) {
		t.Fatal("removal without rule accepted")
	}
	if err := s.Decide(o.CaseID, m1, "remove", "P1", "x"); !errors.Is(err, ErrState) {
		t.Fatal("removal without reason accepted")
	}
	if err := s.Decide(o.CaseID, m1, "remove", "P1", "Opakovaná reklama."); err != nil {
		t.Fatal(err)
	}
	p, _ := s.GetPost(id)
	if p.Status != "removed" || p.RemovalRule != "P1" {
		t.Fatal("not removed")
	}
	if err := s.Decide(o.CaseID, m1, "keep", "", "znovu"); !errors.Is(err, ErrState) {
		t.Fatal("decided twice")
	}
	if err := s.Appeal(o.CaseID, "Nejde o reklamu, ale o doporučení."); err != nil {
		t.Fatal(err)
	}
	if err := s.Appeal(o.CaseID, "druhé odvolání ......"); !errors.Is(err, ErrState) {
		t.Fatal("second appeal")
	}
	if err := s.DecideAppeal(o.CaseID, m1, "reversed", "sám sobě"); !errors.Is(err, ErrForbidden) {
		t.Fatal("same moderator reviewed own decision")
	}
	if err := s.DecideAppeal(o.CaseID, m2, "reversed", "Nejde o spam."); err != nil {
		t.Fatal(err)
	}
	p, _ = s.GetPost(id)
	if p.Status != "visible" {
		t.Fatal("not restored")
	}
	log, _ := s.CaseLog(o.CaseID)
	if len(log) != 2 {
		t.Fatalf("audit log %d", len(log))
	}
	// re-reporting a kept post: new case, no count bonus
	o2 := report(t, s, id, "spam", "r9", 1e6)
	c2, _ := s.GetCase(o2.CaseID)
	if !c2.PriorKeep || c2.Priority != 20 {
		t.Fatalf("prior keep handling %+v", c2)
	}
	// appeal window
	s.Decide(o2.CaseID, m1, "keep", "", "Bez porušení.")
	c.t = c.t.Add(200 * 24 * time.Hour)
	if err := s.Appeal(o2.CaseID, "pozdní odvolání ...."); !errors.Is(err, ErrState) {
		t.Fatal("appeal after window")
	}
}

func TestAICanOnlyRaisePriority(t *testing.T) {
	s, _ := newStore(t)
	id := mkPost(t, s, "x")
	o := report(t, s, id, "threat", "r", 1e6)
	before, _ := s.GetCase(o.CaseID)
	s.SetAI(o.CaseID, AIAssessment{Category: "none", Confidence: 0.99, Priority: "low", Model: "m"})
	after, _ := s.GetCase(o.CaseID)
	if after.Priority < before.Priority {
		t.Fatal("AI lowered priority")
	}
	if after.Status != "open" {
		t.Fatal("AI changed status")
	}
	s.SetAI(o.CaseID, AIAssessment{Category: "threat", Confidence: 0.9, Priority: "high", Model: "m"})
	raised, _ := s.GetCase(o.CaseID)
	if raised.Priority != before.Priority+10 {
		t.Fatalf("AI raise %d -> %d", before.Priority, raised.Priority)
	}
}

func TestLockoutAndSessions(t *testing.T) {
	s, c := newStore(t)
	id, _ := s.CreateModerator("m", "h", "t", "admin")
	for i := 0; i < MaxFailedLogins; i++ {
		s.LoginFailed(id)
	}
	m, _ := s.ModeratorByID(id)
	if m.LockedUntil <= c.t.Unix() {
		t.Fatal("not locked")
	}
	s.CreateSession(key("tok"), id, "csrf")
	if _, csrf, err := s.Session(key("tok")); err != nil || csrf != "csrf" {
		t.Fatal("session")
	}
	c.t = c.t.Add(2 * time.Hour)
	if _, _, err := s.Session(key("tok")); err == nil {
		t.Fatal("idle session not expired")
	}
}

// Regression (review H3): purge must not erase a post removed again recently
// just because an older case about it is past retention.
func TestPurgeOnlyAfterLatestDecisionAged(t *testing.T) {
	s, c := newStore(t)
	m1, _ := s.CreateModerator("m1", "x", "x", "moderator")
	m2, _ := s.CreateModerator("m2", "x", "x", "admin")
	id := mkPost(t, s, "sporný text")
	o := report(t, s, id, "spam", "r1", 1e6)
	s.Decide(o.CaseID, m1, "remove", "P1", "Reklama.")
	s.Appeal(o.CaseID, "Není to reklama, ale recenze.")
	s.DecideAppeal(o.CaseID, m2, "reversed", "Recenze, ponecháno.")
	c.t = c.t.Add(200 * 24 * time.Hour)
	o2 := report(t, s, id, "fraud", "r2", 1e6)
	s.Decide(o2.CaseID, m1, "remove", "P2", "Podvodný odkaz.")
	s.Purge()
	if p, _ := s.GetPost(id); p.Body == "" {
		t.Fatal("fresh removal purged")
	}
	c.t = c.t.Add(RetentionRemovedBody*time.Second + time.Hour)
	s.Purge()
	if p, _ := s.GetPost(id); p.Body != "" {
		t.Fatal("aged removal not purged")
	}
}

// Regression (review M4): fresh identities cannot claim a severe category to
// jump the queue or trigger e-mails, but a single fresh severe report still
// outranks a pile of spam reports.
func TestFreshSevereReportIsDiscounted(t *testing.T) {
	s, _ := newStore(t)
	a := mkPost(t, s, "a")
	b := mkPost(t, s, "b")
	var o ReportOutcome
	for i := 0; i < 3; i++ {
		o = report(t, s, a, "violence", fmt.Sprint("fresh", i), 10)
	}
	if o.Severe {
		t.Fatal("three fresh identities triggered a severe case")
	}
	c, _ := s.GetCase(o.CaseID)
	if c.Priority >= 100 {
		t.Fatalf("fresh reports got full severity: %d", c.Priority)
	}
	for i := 0; i < 50; i++ {
		report(t, s, b, "spam", fmt.Sprint("s", i), 1e6)
	}
	q, _ := s.Queue("open", 10)
	if q[0].TargetID != a {
		t.Fatal("fresh violence report should still outrank spam")
	}
}
