package store

import "context"

// SchemaSQL is the embedded initial schema + seed data (mirrors migrations/001_init.sql).
const SchemaSQL = `-- Rani initial schema (idempotent).
-- Embedded as store.SchemaSQL in internal/store/migrations.go.

CREATE TABLE IF NOT EXISTS boards (
    id                 SMALLSERIAL PRIMARY KEY,
    slug               TEXT NOT NULL UNIQUE,
    title_ar           TEXT NOT NULL,
    description_ar     TEXT NOT NULL DEFAULT '',
    default_anon       TEXT NOT NULL DEFAULT 'Charmol',
    enable_poster_id   BOOLEAN NOT NULL DEFAULT FALSE,
    bump_limit         INT NOT NULL DEFAULT 300,
    max_active_threads INT NOT NULL DEFAULT 150,
    image_required_op  BOOLEAN NOT NULL DEFAULT TRUE,
    is_nsfw            BOOLEAN NOT NULL DEFAULT FALSE,
    next_post_no       BIGINT NOT NULL DEFAULT 1,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS media_blobs (
    hash         TEXT PRIMARY KEY,
    mime_type    TEXT NOT NULL,
    size_bytes   INT NOT NULL DEFAULT 0,
    width        INT NOT NULL DEFAULT 0,
    height       INT NOT NULL DEFAULT 0,
    duration_ms  INT NOT NULL DEFAULT 0,
    thumb_width  INT NOT NULL DEFAULT 0,
    thumb_height INT NOT NULL DEFAULT 0,
    phash        BIGINT NOT NULL DEFAULT 0,
    ref_count    INT NOT NULL DEFAULT 1,
    is_banned    BOOLEAN NOT NULL DEFAULT FALSE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS threads (
    board_id     SMALLINT NOT NULL REFERENCES boards(id),
    id           BIGINT NOT NULL,
    subject      TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL DEFAULT 'active',
    is_sticky    BOOLEAN NOT NULL DEFAULT FALSE,
    is_locked    BOOLEAN NOT NULL DEFAULT FALSE,
    reply_count  INT NOT NULL DEFAULT 0,
    image_count  INT NOT NULL DEFAULT 0,
    view_count   BIGINT NOT NULL DEFAULT 0,
    bumped_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (board_id, id)
);

CREATE TABLE IF NOT EXISTS posts (
    board_id          SMALLINT NOT NULL,
    post_no           BIGINT NOT NULL,
    thread_id         BIGINT NOT NULL,
    is_op             BOOLEAN NOT NULL DEFAULT FALSE,
    author_name       TEXT NOT NULL DEFAULT 'Charmol',
    tripcode          TEXT NOT NULL DEFAULT '',
    verified_handle   TEXT NOT NULL DEFAULT '',
    poster_id         TEXT NOT NULL DEFAULT '',
    body_raw          TEXT NOT NULL DEFAULT '',
    body_html         TEXT NOT NULL DEFAULT '',
    media_hash        TEXT NOT NULL DEFAULT '',
    original_filename TEXT NOT NULL DEFAULT '',
    is_spoiler_img    BOOLEAN NOT NULL DEFAULT FALSE,
    delete_token_hash BYTEA,
    ip_token_hash     BYTEA,
    ip_token_epoch    SMALLINT NOT NULL DEFAULT 0,
    is_deleted        BOOLEAN NOT NULL DEFAULT FALSE,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (board_id, post_no)
);

CREATE TABLE IF NOT EXISTS reports (
    id          BIGSERIAL PRIMARY KEY,
    board_id    SMALLINT NOT NULL,
    post_no     BIGINT NOT NULL,
    thread_id   BIGINT NOT NULL DEFAULT 0,
    category    TEXT NOT NULL DEFAULT '',
    reason      TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL DEFAULT 'open',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    resolved_at TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS modlog (
    id         BIGSERIAL PRIMARY KEY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    action     TEXT NOT NULL,
    board_slug TEXT NOT NULL DEFAULT '',
    post_no    BIGINT NOT NULL DEFAULT 0,
    thread_id  BIGINT NOT NULL DEFAULT 0,
    reason     TEXT NOT NULL DEFAULT '',
    staff_tag  TEXT NOT NULL DEFAULT '',
    prev_hash  TEXT NOT NULL DEFAULT '',
    hash       TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS bans (
    id         BIGSERIAL PRIMARY KEY,
    token_hash TEXT NOT NULL,
    scope      TEXT NOT NULL DEFAULT 'board',
    board_slug TEXT NOT NULL DEFAULT '',
    reason     TEXT NOT NULL DEFAULT '',
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS staff_users (
    id            BIGSERIAL PRIMARY KEY,
    username      TEXT NOT NULL UNIQUE,
    role          TEXT NOT NULL,
    password_hash TEXT NOT NULL,
    totp_secret   TEXT NOT NULL DEFAULT '',
    totp_enabled  BOOLEAN NOT NULL DEFAULT FALSE,
    board_scope   TEXT NOT NULL DEFAULT '',
    disabled      BOOLEAN NOT NULL DEFAULT FALSE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS members (
    id           BIGSERIAL PRIMARY KEY,
    subject      TEXT NOT NULL UNIQUE,
    handle       TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_boards_slug_lower
    ON boards (LOWER(slug));

CREATE UNIQUE INDEX IF NOT EXISTS idx_staff_users_username_lower
    ON staff_users (LOWER(username));

CREATE INDEX IF NOT EXISTS idx_threads_board_active
    ON threads (board_id, is_sticky DESC, bumped_at DESC)
    WHERE status = 'active';

CREATE INDEX IF NOT EXISTS idx_threads_board_status_bumped
    ON threads (board_id, status, bumped_at DESC);

CREATE INDEX IF NOT EXISTS idx_threads_status_bumped
    ON threads (status, bumped_at DESC);

CREATE INDEX IF NOT EXISTS idx_posts_thread_live
    ON posts (board_id, thread_id, post_no ASC)
    WHERE is_deleted = FALSE;

CREATE INDEX IF NOT EXISTS idx_posts_board_created
    ON posts (board_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_posts_created
    ON posts (created_at DESC);

CREATE INDEX IF NOT EXISTS idx_posts_media_hash
    ON posts (media_hash)
    WHERE media_hash <> '';

CREATE INDEX IF NOT EXISTS idx_reports_status_created
    ON reports (status, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_modlog_created
    ON modlog (created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS idx_bans_token
    ON bans (token_hash, expires_at DESC);

CREATE INDEX IF NOT EXISTS idx_members_subject
    ON members (subject);

-- Seed boards (IDs are assigned 1..8 on a fresh database).
INSERT INTO boards (slug, title_ar, description_ar, default_anon, enable_poster_id, bump_limit, max_active_threads, image_required_op, is_nsfw) VALUES
    ('b',       'عشوائي',              'كلشي و أي حاجة — بلا فلتر.', 'Charmol', FALSE, 300, 150, FALSE, FALSE),
    ('pol',     'السياسة والمجتمع',    'نقاش السياسة، الاقتصاد، و شؤون المغاربة.', 'Charmol', TRUE, 300, 150, FALSE, FALSE),
    ('memes',   'ميمز',                'الميمز، النكت، و الضحك المغربي.', 'Charmol', FALSE, 300, 150, TRUE, FALSE),
    ('tech',    'تيك وديف',            'برمجة، هواتف، ألعاب، و كلشي تقني.', 'Charmol', FALSE, 300, 150, FALSE, FALSE),
    ('life',    'يوميات',              'الحياة اليومية، الدراسة، الخدمة، و الهجرة.', 'Charmol', FALSE, 300, 150, FALSE, FALSE),
    ('sport',   'كورة ورياضة',         'البطولة، المنتخب، و الرياضة العالمية.', 'Charmol', FALSE, 300, 150, FALSE, FALSE),
    ('kouzina', 'كوزينة',              'الماكلة المغربية و الوصفات.', 'Charmol', FALSE, 300, 150, TRUE, FALSE),
    ('safar',   'سفر',                 'بلاصات زوينة في المغرب و برا.', 'Charmol', FALSE, 300, 150, TRUE, FALSE),
    ('fann',    'فن وموسيقى',          'الموسيقى، الرسم، التصوير، و الإبداع.', 'Charmol', FALSE, 300, 150, TRUE, FALSE),
    ('dahk',    'ضحك و طرائف',         'أحسن النكت و الطرائف.', 'Charmol', FALSE, 300, 150, TRUE, FALSE),
    ('ashab',   'أصحاب',               'نقاشات، أسئلة، و تعارف.', 'Charmol', FALSE, 300, 150, FALSE, FALSE),
    ('akhra',   'أخرى',                'كلشي اللي ما دخلش فالبوردات.', 'Charmol', FALSE, 300, 150, TRUE, FALSE)
ON CONFLICT (slug) DO UPDATE SET title_ar = EXCLUDED.title_ar, description_ar = EXCLUDED.description_ar,
    enable_poster_id = EXCLUDED.enable_poster_id, image_required_op = EXCLUDED.image_required_op;
`

// Migrate applies the embedded schema idempotently.
func (p *PostgresStore) Migrate(ctx context.Context) error {
	if _, err := p.pool.Exec(ctx, SchemaSQL); err != nil {
		return err
	}
	return nil
}
