package store

import (
	"database/sql"
	"errors"
	"time"

	"github.com/hlas-cz/hlas/internal/mod"
)

type NewReport struct {
	TargetType   string // post | comment
	TargetID     int64
	Category     string
	Note         string
	ReporterKey  []byte
	ReporterTier int // mod.AgeTier of the reporting identity
	Contact      string
}

type ReportOutcome struct {
	CaseID    int64
	Duplicate bool // this browser already reported this target in the active case
	Severe    bool // case should trigger an immediate notification
	NewCase   bool
}

// Report files a report. Reports about the same content are grouped into one
// active case; repeated reports from the same browser are ignored. The number
// of reports changes the priority, never the outcome: nothing here hides or
// removes content.
func (s *Store) Report(r NewReport) (ReportOutcome, error) {
	cat, ok := mod.CategoryByID(r.Category)
	if !ok {
		return ReportOutcome{}, ErrState
	}
	if r.TargetType != "post" && r.TargetType != "comment" {
		return ReportOutcome{}, ErrState
	}
	now := s.now()
	tx, err := s.w.Begin()
	if err != nil {
		return ReportOutcome{}, err
	}
	defer tx.Rollback()

	var status string
	q := `SELECT status FROM posts WHERE id = ?`
	if r.TargetType == "comment" {
		q = `SELECT status FROM comments WHERE id = ?`
	}
	if err := tx.QueryRow(q, r.TargetID).Scan(&status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ReportOutcome{}, ErrNotFound
		}
		return ReportOutcome{}, err
	}
	if status != "visible" {
		return ReportOutcome{}, ErrState
	}

	var out ReportOutcome
	err = tx.QueryRow(`SELECT id FROM cases WHERE target_type = ? AND target_id = ? AND status IN ('open','appealed')`, r.TargetType, r.TargetID).Scan(&out.CaseID)
	if errors.Is(err, sql.ErrNoRows) {
		var priorKeep int
		if err := tx.QueryRow(`SELECT count(*) FROM cases WHERE target_type = ? AND target_id = ? AND (
				(decision = 'keep' AND appeal_decision IS NULL) OR (decision='keep' AND appeal_decision='upheld') OR (decision='remove' AND appeal_decision='reversed'))`,
			r.TargetType, r.TargetID).Scan(&priorKeep); err != nil {
			return out, err
		}
		res, err := tx.Exec(`INSERT INTO cases (target_type, target_id, status, created_at, updated_at, category, priority, prior_keep)
			VALUES (?, ?, 'open', ?, ?, ?, ?, ?)`, r.TargetType, r.TargetID, now, now, cat.ID, cat.Severity, b2i(priorKeep > 0))
		if err != nil {
			return out, err
		}
		out.CaseID, _ = res.LastInsertId()
		out.NewCase = true
	} else if err != nil {
		return out, err
	}

	// sqlite-specific: INSERT OR IGNORE implements per-browser dedupe.
	res, err := tx.Exec(`INSERT OR IGNORE INTO reports (case_id, category, note, reporter_key, reporter_tier, contact, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		out.CaseID, cat.ID, r.Note, r.ReporterKey, r.ReporterTier, r.Contact, now)
	if err != nil {
		return out, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		out.Duplicate = true
		return out, tx.Commit()
	}
	sev, err := s.recalcCase(tx, out.CaseID)
	if err != nil {
		return out, err
	}
	out.Severe = sev >= mod.SevereThreshold
	return out, tx.Commit()
}

// recalcCase recomputes the case's aggregate fields from its reports. It
// returns the case's severity.
func (s *Store) recalcCase(tx *sql.Tx, caseID int64) (int, error) {
	rows, err := tx.Query(`SELECT category, reporter_tier, created_at FROM reports WHERE case_id = ? ORDER BY created_at`, caseID)
	if err != nil {
		return 0, err
	}
	var (
		weight float64
		count  int
		times  []int64
		catW   = map[string]float64{} // reporter weight per reported category
	)
	for rows.Next() {
		var c string
		var tier int
		var at int64
		if err := rows.Scan(&c, &tier, &at); err != nil {
			rows.Close()
			return 0, err
		}
		w := mod.ReporterWeight(tier)
		catW[c] += w
		weight += w
		count++
		times = append(times, at)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	// Reporters choose the category, so its severity counts in full only
	// once credible weight backs it (see mod.EffectiveSeverity).
	sev, top := 0, ""
	for c, w := range catW {
		cat, _ := mod.CategoryByID(c)
		if e := mod.EffectiveSeverity(cat.Severity, w); e > sev || (e == sev && c < top) {
			sev, top = e, c
		}
	}
	coord := burst(times)
	var priorKeep, aiRaise int
	var aiPrio sql.NullString
	var aiConf sql.NullFloat64
	if err := tx.QueryRow(`SELECT prior_keep, ai_priority, ai_confidence FROM cases WHERE id = ?`, caseID).Scan(&priorKeep, &aiPrio, &aiConf); err != nil {
		return 0, err
	}
	if aiPrio.String == "high" && aiConf.Float64 >= 0.7 {
		aiRaise = 1
	}
	p := mod.Priority(mod.PriorityInput{Severity: sev, Weight: weight, Coordination: coord, PriorKeep: priorKeep == 1, AIRaise: aiRaise == 1})
	_, err = tx.Exec(`UPDATE cases SET category = ?, priority = ?, report_count = ?, weight = ?, coordination = MAX(coordination, ?), updated_at = ? WHERE id = ?`,
		top, p, count, weight, b2i(coord), s.now(), caseID)
	return sev, err
}

// burst reports whether BurstCount reports fall within any BurstWindow.
// times must be sorted ascending (the query orders them). O(n).
func burst(times []int64) bool {
	for i := 0; i+mod.BurstCount-1 < len(times); i++ {
		if times[i+mod.BurstCount-1]-times[i] <= mod.BurstWindow {
			return true
		}
	}
	return false
}

type Case struct {
	ID           int64
	TargetType   string
	TargetID     int64
	Status       string
	CreatedAt    time.Time
	Category     string
	Priority     int
	ReportCount  int
	Weight       float64
	Coordination bool
	PriorKeep    bool
	Notified     bool

	AICategory   string
	AIConfidence float64
	AIReason     string
	AIRule       string
	AIPriority   string
	AIModel      string
	AIPrompt     string

	Decision       string
	DecisionRule   string
	DecisionReason string
	DecidedBy      int64
	DecidedAt      time.Time

	AppealText      string
	AppealAt        time.Time
	AppealDecision  string
	AppealReason    string
	AppealBy        int64
	AppealDecidedAt time.Time
}

const caseCols = `id, target_type, target_id, status, created_at, category, priority, report_count, weight, coordination, prior_keep, notified,
	COALESCE(ai_category,''), COALESCE(ai_confidence,0), COALESCE(ai_reason,''), COALESCE(ai_rule,''), COALESCE(ai_priority,''), COALESCE(ai_model,''), COALESCE(ai_prompt_version,''),
	COALESCE(decision,''), decision_rule, decision_reason, COALESCE(decided_by,0), COALESCE(decided_at,0),
	appeal_text, COALESCE(appeal_at,0), COALESCE(appeal_decision,''), appeal_reason, COALESCE(appeal_by,0), COALESCE(appeal_decided_at,0)`

func scanCase(sc interface{ Scan(...any) error }) (*Case, error) {
	var c Case
	var created, decided, appealAt, appealDec int64
	var coord, prior, notified int
	err := sc.Scan(&c.ID, &c.TargetType, &c.TargetID, &c.Status, &created, &c.Category, &c.Priority, &c.ReportCount, &c.Weight, &coord, &prior, &notified,
		&c.AICategory, &c.AIConfidence, &c.AIReason, &c.AIRule, &c.AIPriority, &c.AIModel, &c.AIPrompt,
		&c.Decision, &c.DecisionRule, &c.DecisionReason, &c.DecidedBy, &decided,
		&c.AppealText, &appealAt, &c.AppealDecision, &c.AppealReason, &c.AppealBy, &appealDec)
	if err != nil {
		return nil, err
	}
	c.CreatedAt = time.Unix(created, 0)
	c.Coordination, c.PriorKeep, c.Notified = coord == 1, prior == 1, notified == 1
	if decided > 0 {
		c.DecidedAt = time.Unix(decided, 0)
	}
	if appealAt > 0 {
		c.AppealAt = time.Unix(appealAt, 0)
	}
	if appealDec > 0 {
		c.AppealDecidedAt = time.Unix(appealDec, 0)
	}
	return &c, nil
}

func (s *Store) GetCase(id int64) (*Case, error) {
	c, err := scanCase(s.r.QueryRow(`SELECT `+caseCols+` FROM cases WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return c, err
}

// Queue lists cases needing a human, highest priority first.
func (s *Store) Queue(status string, limit int) ([]*Case, error) {
	rows, err := s.r.Query(`SELECT `+caseCols+` FROM cases WHERE status = ? ORDER BY priority DESC, created_at LIMIT ?`, status, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Case
	for rows.Next() {
		c, err := scanCase(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

type CaseReport struct {
	Category  string
	Note      string
	Tier      int
	Contact   string
	CreatedAt time.Time
}

func (s *Store) CaseReports(caseID int64) ([]CaseReport, error) {
	rows, err := s.r.Query(`SELECT category, note, reporter_tier, contact, created_at FROM reports WHERE case_id = ? ORDER BY created_at LIMIT 200`, caseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CaseReport
	for rows.Next() {
		var r CaseReport
		var at int64
		if err := rows.Scan(&r.Category, &r.Note, &r.Tier, &r.Contact, &at); err != nil {
			return nil, err
		}
		r.CreatedAt = time.Unix(at, 0)
		out = append(out, r)
	}
	return out, rows.Err()
}

// MarkNotified records that an e-mail was sent for the case (one per case).
func (s *Store) MarkNotified(caseID int64) (bool, error) {
	res, err := s.w.Exec(`UPDATE cases SET notified = 1 WHERE id = ? AND notified = 0`, caseID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// AIAssessment is stored next to the case for the moderator to read.
type AIAssessment struct {
	Category      string
	Confidence    float64
	Reason        string
	Rule          string
	Priority      string
	Model         string
	PromptVersion string
}

// CasesAwaitingAI returns open cases without an AI assessment.
func (s *Store) CasesAwaitingAI(limit int) ([]*Case, error) {
	rows, err := s.r.Query(`SELECT `+caseCols+` FROM cases WHERE status = 'open' AND ai_model IS NULL ORDER BY priority DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Case
	for rows.Next() {
		c, err := scanCase(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SetAI stores the AI output. The AI can only raise priority (via
// recalcCase); it has no way to change status or content.
func (s *Store) SetAI(caseID int64, a AIAssessment) error {
	tx, err := s.w.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE cases SET ai_category=?, ai_confidence=?, ai_reason=?, ai_rule=?, ai_priority=?, ai_model=?, ai_prompt_version=? WHERE id = ?`,
		a.Category, a.Confidence, a.Reason, a.Rule, a.Priority, a.Model, a.PromptVersion, caseID); err != nil {
		return err
	}
	if _, err := s.recalcCase(tx, caseID); err != nil {
		return err
	}
	return tx.Commit()
}

// TargetText returns the content under review for the moderator and AI.
func (s *Store) TargetText(targetType string, id int64) (body, url string, postID int64, err error) {
	if targetType == "comment" {
		err = s.r.QueryRow(`SELECT body, post_id FROM comments WHERE id = ?`, id).Scan(&body, &postID)
		return
	}
	err = s.r.QueryRow(`SELECT body, url FROM posts WHERE id = ?`, id).Scan(&body, &url)
	postID = id
	return
}

// Decide records a first-instance decision. A decision always needs a rule
// (for removal) and a written reason; both are shown publicly in place of
// removed content (statement of reasons, DSA art. 17).
func (s *Store) Decide(caseID, moderatorID int64, decision, rule, reason string) error {
	if decision != "keep" && decision != "remove" {
		return ErrState
	}
	if decision == "remove" {
		if _, ok := mod.RuleByID(rule); !ok {
			return ErrState
		}
	}
	if len(reason) < 5 {
		return ErrState
	}
	now := s.now()
	tx, err := s.w.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var tt string
	var tid int64
	if err := tx.QueryRow(`SELECT target_type, target_id FROM cases WHERE id = ? AND status = 'open'`, caseID).Scan(&tt, &tid); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrState
		}
		return err
	}
	if _, err := tx.Exec(`UPDATE cases SET status='decided', decision=?, decision_rule=?, decision_reason=?, decided_by=?, decided_at=?, updated_at=? WHERE id = ?`,
		decision, rule, reason, moderatorID, now, now, caseID); err != nil {
		return err
	}
	if decision == "remove" {
		if err := setTargetStatus(tx, tt, tid, "removed", rule, reason); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO mod_log (case_id, moderator_id, action, rule, reason, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		caseID, moderatorID, "decide:"+decision, rule, reason, now); err != nil {
		return err
	}
	defer s.invalidateFeeds()
	return tx.Commit()
}

func setTargetStatus(tx *sql.Tx, tt string, id int64, status, rule, reason string) error {
	table := "posts"
	if tt == "comment" {
		table = "comments"
	}
	// table is one of two constants above, never user input.
	_, err := tx.Exec(`UPDATE `+table+` SET status = ?, removal_rule = ?, removal_reason = ? WHERE id = ? AND status != 'deleted'`, status, rule, reason, id)
	return err
}

// AppealWindow: decisions can be appealed for six months (DSA art. 20).
const AppealWindow = 182 * 24 * 3600

// Appeal requests review of a decided case. Only one appeal per case.
func (s *Store) Appeal(caseID int64, text string) error {
	if len(text) < 10 {
		return ErrState
	}
	now := s.now()
	res, err := s.w.Exec(`UPDATE cases SET status='appealed', appeal_text=?, appeal_at=?, updated_at=? WHERE id = ? AND status='decided' AND appeal_at IS NULL AND decided_at > ?`,
		text, now, now, caseID, now-AppealWindow)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrState
	}
	return nil
}

// DecideAppeal resolves an appeal. Separation of duties: the moderator who
// made the original decision cannot review it.
func (s *Store) DecideAppeal(caseID, moderatorID int64, outcome, reason string) error {
	if outcome != "upheld" && outcome != "reversed" {
		return ErrState
	}
	if len(reason) < 5 {
		return ErrState
	}
	now := s.now()
	tx, err := s.w.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var tt, decision string
	var tid, decidedBy int64
	if err := tx.QueryRow(`SELECT target_type, target_id, decision, decided_by FROM cases WHERE id = ? AND status='appealed'`, caseID).Scan(&tt, &tid, &decision, &decidedBy); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrState
		}
		return err
	}
	if decidedBy == moderatorID {
		return ErrForbidden
	}
	if _, err := tx.Exec(`UPDATE cases SET status='closed', appeal_decision=?, appeal_reason=?, appeal_by=?, appeal_decided_at=?, updated_at=? WHERE id = ?`,
		outcome, reason, moderatorID, now, now, caseID); err != nil {
		return err
	}
	if outcome == "reversed" {
		if decision == "remove" {
			if err := setTargetStatus(tx, tt, tid, "visible", "", ""); err != nil {
				return err
			}
		}
		// A reversed "keep" means the content must now be removed. The
		// reviewer must pick a rule; we reuse the AI/category rule only as
		// a default shown in the form, never automatically.
	}
	if _, err := tx.Exec(`INSERT INTO mod_log (case_id, moderator_id, action, reason, created_at) VALUES (?, ?, ?, ?, ?)`,
		caseID, moderatorID, "appeal:"+outcome, reason, now); err != nil {
		return err
	}
	defer s.invalidateFeeds()
	return tx.Commit()
}

// RemoveAfterAppeal removes content when an appeal against "keep" succeeds.
func (s *Store) RemoveAfterAppeal(caseID, moderatorID int64, rule, reason string) error {
	if _, ok := mod.RuleByID(rule); !ok || len(reason) < 5 {
		return ErrState
	}
	tx, err := s.w.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var tt string
	var tid int64
	var decidedBy int64
	if err := tx.QueryRow(`SELECT target_type, target_id, decided_by FROM cases WHERE id = ? AND status='closed' AND decision='keep' AND appeal_decision='reversed'`, caseID).Scan(&tt, &tid, &decidedBy); err != nil {
		return ErrState
	}
	if decidedBy == moderatorID { // separation of duties, as in DecideAppeal
		return ErrForbidden
	}
	if err := setTargetStatus(tx, tt, tid, "removed", rule, reason); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO mod_log (case_id, moderator_id, action, rule, reason, created_at) VALUES (?, ?, 'appeal:remove', ?, ?, ?)`,
		caseID, moderatorID, rule, reason, s.now()); err != nil {
		return err
	}
	defer s.invalidateFeeds()
	return tx.Commit()
}

// LatestDecidedCase returns the most recent decided case for a target, used to
// show the statement of reasons and the appeal form.
func (s *Store) LatestDecidedCase(targetType string, id int64) (*Case, error) {
	c, err := scanCase(s.r.QueryRow(`SELECT `+caseCols+` FROM cases WHERE target_type = ? AND target_id = ? AND decision IS NOT NULL ORDER BY decided_at DESC LIMIT 1`, targetType, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return c, err
}

// ReporterKeyInCase reports whether a reporter key belongs to the case. Used
// to let reporters appeal a "keep" decision.
func (s *Store) ReporterKeyInCase(caseID int64, key []byte) (bool, error) {
	var ok bool
	err := s.r.QueryRow(`SELECT EXISTS (SELECT 1 FROM reports WHERE case_id = ? AND reporter_key = ?)`, caseID, key).Scan(&ok)
	return ok, err
}

// Stats for the public transparency page. Aggregates only.
type Stats struct {
	Posts, Comments          int
	CasesOpen, CasesDecided  int
	Removed, Kept            int
	Appeals, AppealsReversed int
	ByCategory               map[string]int
	RemovedByRule            map[string]int
}

// StatsTTL: the transparency page scans whole tables, so it is computed at
// most once per minute.
const StatsTTL = time.Minute

func (s *Store) Stats() (Stats, error) {
	now := s.Now()
	s.statsMu.Lock()
	defer s.statsMu.Unlock()
	if !s.statsAt.IsZero() && now.Sub(s.statsAt) < StatsTTL && !now.Before(s.statsAt) {
		return s.stats, nil
	}
	st, err := s.computeStats()
	if err == nil {
		s.stats, s.statsAt = st, now
	}
	return st, err
}

func (s *Store) computeStats() (Stats, error) {
	st := Stats{ByCategory: map[string]int{}, RemovedByRule: map[string]int{}}
	err := s.r.QueryRow(`SELECT
		(SELECT count(*) FROM posts WHERE is_test=0),
		(SELECT count(*) FROM comments WHERE is_test=0),
		(SELECT count(*) FROM cases WHERE status IN ('open','appealed')),
		(SELECT count(*) FROM cases WHERE decision IS NOT NULL),
		(SELECT count(*) FROM cases WHERE decision='remove'),
		(SELECT count(*) FROM cases WHERE decision='keep'),
		(SELECT count(*) FROM cases WHERE appeal_at IS NOT NULL),
		(SELECT count(*) FROM cases WHERE appeal_decision='reversed')`).Scan(
		&st.Posts, &st.Comments, &st.CasesOpen, &st.CasesDecided, &st.Removed, &st.Kept, &st.Appeals, &st.AppealsReversed)
	if err != nil {
		return st, err
	}
	rows, err := s.r.Query(`SELECT category, count(*) FROM cases GROUP BY category`)
	if err != nil {
		return st, err
	}
	for rows.Next() {
		var c string
		var n int
		if err := rows.Scan(&c, &n); err != nil {
			rows.Close()
			return st, err
		}
		st.ByCategory[c] = n
	}
	rows.Close()
	rows, err = s.r.Query(`SELECT decision_rule, count(*) FROM cases WHERE decision='remove' GROUP BY decision_rule`)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var c string
		var n int
		if err := rows.Scan(&c, &n); err != nil {
			return st, err
		}
		st.RemovedByRule[c] = n
	}
	return st, rows.Err()
}
