-- hlas. initial schema.
-- Every column has a purpose; PRIVACY.md lists what is stored and why.
-- Deliberately absent: IP addresses, user agents, e-mail of posters,
-- browsing history, any per-user profile.

CREATE TABLE posts (
    id            INTEGER PRIMARY KEY,
    created_at    INTEGER NOT NULL,            -- unix seconds
    country       TEXT    NOT NULL,            -- ISO code of the national space (CZ = hlas.)
    nickname      TEXT    NOT NULL DEFAULT '', -- '' = anonymous towards other users
    tripcode      TEXT    NOT NULL DEFAULT '', -- short tag that makes nickname impersonation visible
    body          TEXT    NOT NULL,
    url           TEXT    NOT NULL DEFAULT '',
    -- author_key = HMAC(secret, browser token | nonce). The per-post nonce makes
    -- posts by the same browser unlinkable inside the database.
    author_key    BLOB    NOT NULL,
    nonce         BLOB    NOT NULL,
    content_hash  BLOB    NOT NULL,            -- duplicate/spam detection
    up            INTEGER NOT NULL DEFAULT 0,
    down          INTEGER NOT NULL DEFAULT 0,
    score         INTEGER NOT NULL DEFAULT 0,  -- up - down, always maintained, only shown when public
    -- Votes from identities at least rank.RevealMinAge old. Only these count
    -- towards revealing the score, so freshly minted identities cannot force
    -- an early reveal (see ALGORITHM.md 3.5).
    mature_votes  INTEGER NOT NULL DEFAULT 0,
    score_public  INTEGER NOT NULL DEFAULT 0,  -- 1 once the threshold has been reached; never reset
    revealed_at   INTEGER,
    hot           REAL    NOT NULL,            -- rank.Hot with effective score
    comment_count INTEGER NOT NULL DEFAULT 0,
    status        TEXT    NOT NULL DEFAULT 'visible' CHECK (status IN ('visible','removed','deleted')),
    removal_rule  TEXT    NOT NULL DEFAULT '',
    removal_reason TEXT   NOT NULL DEFAULT '',
    is_test       INTEGER NOT NULL DEFAULT 0
);
-- Each ordering index ends with id so the tie-breaker needs no extra sort,
-- and keyset pagination ("older than (t, id)") is a single index seek.
CREATE INDEX posts_new  ON posts(country, status, created_at DESC, id DESC);
CREATE INDEX posts_hot  ON posts(country, status, hot DESC, id DESC);
CREATE INDEX posts_top  ON posts(country, status, score_public, created_at);
CREATE INDEX posts_hash ON posts(content_hash, created_at);

-- Hashtags. tag = normalised key (lowercase, no diacritics); label = first
-- spelling seen, for display. Only used for filtering and the trending bar.
CREATE TABLE tags (
    tag   TEXT PRIMARY KEY,
    label TEXT NOT NULL
) WITHOUT ROWID;
CREATE TABLE post_tags (
    tag        TEXT    NOT NULL,
    post_id    INTEGER NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
    country    TEXT    NOT NULL,
    created_at INTEGER NOT NULL,
    -- HMAC(secret, "trend" | browser token | tag | UTC day): trending counts
    -- distinct authors per tag per day, so one browser cannot push a tag by
    -- posting repeatedly. Links only same-tag posts of one browser within
    -- one day; nothing across tags or days.
    trend_key  BLOB    NOT NULL,
    PRIMARY KEY (tag, post_id)
) WITHOUT ROWID;
CREATE INDEX post_tags_feed  ON post_tags(country, tag, created_at DESC, post_id DESC);
CREATE INDEX post_tags_trend ON post_tags(country, created_at);
CREATE INDEX post_tags_post  ON post_tags(post_id);

-- One row per (post, browser). voter_key = HMAC(secret, browser token | post id),
-- so the votes of one browser cannot be linked across posts from the DB alone.
CREATE TABLE votes (
    post_id    INTEGER NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
    voter_key  BLOB    NOT NULL,
    value      INTEGER NOT NULL CHECK (value IN (-1, 1)),
    mature     INTEGER NOT NULL DEFAULT 0, -- 1 bit: identity was ≥ RevealMinAge old when voting
    created_at INTEGER NOT NULL,
    PRIMARY KEY (post_id, voter_key)
) WITHOUT ROWID;

CREATE TABLE comments (
    id         INTEGER PRIMARY KEY,
    post_id    INTEGER NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    nickname   TEXT    NOT NULL DEFAULT '',
    tripcode   TEXT    NOT NULL DEFAULT '',
    body       TEXT    NOT NULL,
    author_key BLOB    NOT NULL,
    nonce      BLOB    NOT NULL,
    status     TEXT    NOT NULL DEFAULT 'visible' CHECK (status IN ('visible','removed','deleted')),
    removal_rule   TEXT NOT NULL DEFAULT '',
    removal_reason TEXT NOT NULL DEFAULT '',
    is_test    INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX comments_post ON comments(post_id, created_at);

-- Full-text search; remove_diacritics lets "zluty" find "žlutý".
CREATE VIRTUAL TABLE posts_fts USING fts5(
    body, content='posts', content_rowid='id',
    tokenize='unicode61 remove_diacritics 2'
);
CREATE TRIGGER posts_ai AFTER INSERT ON posts BEGIN
    INSERT INTO posts_fts(rowid, body) VALUES (new.id, new.body);
END;
CREATE TRIGGER posts_ad AFTER DELETE ON posts BEGIN
    INSERT INTO posts_fts(posts_fts, rowid, body) VALUES ('delete', old.id, old.body);
END;
CREATE TRIGGER posts_au AFTER UPDATE OF body ON posts BEGIN
    INSERT INTO posts_fts(posts_fts, rowid, body) VALUES ('delete', old.id, old.body);
    INSERT INTO posts_fts(rowid, body) VALUES (new.id, new.body);
END;

-- Moderation: one case groups all reports about one piece of content.
CREATE TABLE cases (
    id            INTEGER PRIMARY KEY,
    target_type   TEXT    NOT NULL CHECK (target_type IN ('post','comment')),
    target_id     INTEGER NOT NULL,
    status        TEXT    NOT NULL DEFAULT 'open' CHECK (status IN ('open','decided','appealed','closed')),
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL,
    category      TEXT    NOT NULL,           -- most severe reported category
    priority      INTEGER NOT NULL,
    report_count  INTEGER NOT NULL DEFAULT 0,
    weight        REAL    NOT NULL DEFAULT 0, -- sum of reporter weights
    coordination  INTEGER NOT NULL DEFAULT 0, -- 1 = burst pattern, shown to moderator
    prior_keep    INTEGER NOT NULL DEFAULT 0, -- 1 = same content was already reviewed and kept
    notified      INTEGER NOT NULL DEFAULT 0,
    -- Optional AI pre-classification. Advisory only.
    ai_category   TEXT, ai_confidence REAL, ai_reason TEXT, ai_rule TEXT,
    ai_priority   TEXT, ai_model TEXT, ai_prompt_version TEXT,
    -- First-instance decision
    decision        TEXT CHECK (decision IN ('keep','remove')),
    decision_rule   TEXT NOT NULL DEFAULT '',
    decision_reason TEXT NOT NULL DEFAULT '',
    decided_by      INTEGER REFERENCES moderators(id),
    decided_at      INTEGER,
    -- Review (appeal)
    appeal_text     TEXT NOT NULL DEFAULT '',
    appeal_at       INTEGER,
    appeal_decision TEXT CHECK (appeal_decision IN ('upheld','reversed')),
    appeal_reason   TEXT NOT NULL DEFAULT '',
    appeal_by       INTEGER REFERENCES moderators(id),
    appeal_decided_at INTEGER
);
CREATE UNIQUE INDEX cases_one_active ON cases(target_type, target_id) WHERE status IN ('open','appealed');
CREATE INDEX cases_queue ON cases(status, priority DESC, created_at);
CREATE INDEX cases_target ON cases(target_type, target_id, decided_at);

CREATE TABLE reports (
    id            INTEGER PRIMARY KEY,
    case_id       INTEGER NOT NULL REFERENCES cases(id) ON DELETE CASCADE,
    category      TEXT    NOT NULL,
    note          TEXT    NOT NULL DEFAULT '',
    -- reporter_key = HMAC(secret, browser token | target). Deduplicates reports
    -- from one browser on one target without linking its other reports.
    reporter_key  BLOB    NOT NULL,
    -- Coarse age of the reporting browser identity: 0 = under 1 h, 1 = under
    -- 1 day, 2 = older. Never raw seconds: created_at minus an exact age would
    -- equal the token's issue time and link all reports of one browser.
    reporter_tier INTEGER NOT NULL CHECK (reporter_tier IN (0,1,2)),
    contact       TEXT    NOT NULL DEFAULT '', -- optional, only for formal notices; purged after retention
    created_at    INTEGER NOT NULL,
    UNIQUE (case_id, reporter_key)
);
CREATE INDEX reports_time ON reports(case_id, created_at);

CREATE TABLE moderators (
    id          INTEGER PRIMARY KEY,
    name        TEXT    NOT NULL UNIQUE,
    pw_hash     TEXT    NOT NULL,
    totp_secret TEXT    NOT NULL,
    role        TEXT    NOT NULL CHECK (role IN ('moderator','admin')),
    created_at  INTEGER NOT NULL,
    disabled    INTEGER NOT NULL DEFAULT 0,
    failed_logins INTEGER NOT NULL DEFAULT 0,
    locked_until  INTEGER NOT NULL DEFAULT 0,
    totp_step     INTEGER NOT NULL DEFAULT 0 -- last accepted TOTP time step: codes are single-use
);

CREATE TABLE admin_sessions (
    token_hash   BLOB    PRIMARY KEY,
    moderator_id INTEGER NOT NULL REFERENCES moderators(id) ON DELETE CASCADE,
    csrf         TEXT    NOT NULL,
    created_at   INTEGER NOT NULL,
    last_seen    INTEGER NOT NULL
) WITHOUT ROWID;

-- Append-only audit trail of moderator actions.
CREATE TABLE mod_log (
    id           INTEGER PRIMARY KEY,
    case_id      INTEGER NOT NULL REFERENCES cases(id),
    moderator_id INTEGER NOT NULL REFERENCES moderators(id),
    action       TEXT    NOT NULL,
    rule         TEXT    NOT NULL DEFAULT '',
    reason       TEXT    NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL
);

-- Daily adaptive threshold history (public on /algoritmus).
CREATE TABLE thresholds (
    day         TEXT    PRIMARY KEY, -- YYYY-MM-DD UTC
    value       INTEGER NOT NULL,
    mean7       REAL    NOT NULL,
    mean30      REAL    NOT NULL,
    age_days    INTEGER NOT NULL,
    computed_at INTEGER NOT NULL
);
