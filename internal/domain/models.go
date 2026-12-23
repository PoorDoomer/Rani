package domain

import "time"

// Board is a top-level category/board (e.g. dahk, memes, kouzina).
type Board struct {
	ID                int16  `json:"id"`
	Slug              string `json:"slug"`
	TitleAr           string `json:"title_ar"`
	DescriptionAr     string `json:"description_ar"`
	DefaultAnon       string `json:"default_anon"`
	EnablePosterID    bool   `json:"enable_poster_id"`
	BumpLimit         int    `json:"bump_limit"`
	MaxActiveThreads  int    `json:"max_active_threads"`
	ImageRequiredOP   bool   `json:"image_required_op"`
	IsNSFW            bool   `json:"is_nsfw"`
	ActiveThreadCount int    `json:"active_thread_count,omitempty"`
	PostCount         int64  `json:"post_count,omitempty"`
}

// Media is a content-addressed, sanitized media blob.
type Media struct {
	BLAKE3      string    `json:"blake3"`
	MimeType    string    `json:"mime_type"`
	SizeBytes   int       `json:"size_bytes"`
	Width       int       `json:"width"`
	Height      int       `json:"height"`
	DurationMs  int       `json:"duration_ms,omitempty"`
	ThumbWidth  int       `json:"thumb_width"`
	ThumbHeight int       `json:"thumb_height"`
	PHash       int64     `json:"phash"`
	RefCount    int       `json:"ref_count"`
	IsBanned    bool      `json:"is_banned"`
	CreatedAt   time.Time `json:"created_at"`
}

// Thread is an OP container with bump/lifecycle metadata.
type Thread struct {
	ID          int64     `json:"id"`
	BoardID     int16     `json:"board_id"`
	BoardSlug   string    `json:"board_slug,omitempty"`
	BoardTitle  string    `json:"board_title,omitempty"`
	OPPostNo    int64     `json:"op_post_no"`
	Subject     string    `json:"subject"`
	Status      string    `json:"status"`
	IsSticky    bool      `json:"is_sticky"`
	IsLocked    bool      `json:"is_locked"`
	ReplyCount  int       `json:"reply_count"`
	ImageCount  int       `json:"image_count"`
	ViewCount   int64     `json:"view_count"`
	BumpedAt    time.Time `json:"bumped_at"`
	CreatedAt   time.Time `json:"created_at"`
	OP          *Post     `json:"op,omitempty"`
	LastReplies []Post    `json:"last_replies,omitempty"`
}

// Post is an anonymous or optionally pseudonymous post.
type Post struct {
	BoardID          int16     `json:"board_id"`
	PostNo           int64     `json:"post_no"`
	ThreadID         int64     `json:"thread_id"`
	IsOP             bool      `json:"is_op"`
	AuthorName       string    `json:"author_name"`
	Tripcode         string    `json:"tripcode,omitempty"`
	VerifiedHandle   string    `json:"verified_handle,omitempty"`
	PosterID         string    `json:"poster_id,omitempty"`
	BodyRaw          string    `json:"body_raw"`
	BodyHTML         string    `json:"body_html,omitempty"`
	MediaHash        string    `json:"media_hash,omitempty"`
	Media            *Media    `json:"media,omitempty"`
	OriginalFilename string    `json:"original_filename,omitempty"`
	IsSpoilerImg     bool      `json:"is_spoiler_img"`
	DeleteTokenHash  []byte    `json:"-"`
	IPTokenHash      []byte    `json:"-"`
	IPTokenEpoch     int16     `json:"-"`
	IsDeleted        bool      `json:"is_deleted"`
	CreatedAt        time.Time `json:"created_at"`
}

// Stats are homepage counters.
type Stats struct {
	ImagesTotal  int64 `json:"images_total"`
	PostsToday   int64 `json:"posts_today"`
	ActivePeople int64 `json:"active_people"`
	TotalThreads int64 `json:"total_threads"`
	TotalPosts   int64 `json:"total_posts"`
	OnlineNow    int   `json:"online_now"`
}

// Report is an anonymous post report.
type Report struct {
	ID         int64      `json:"id"`
	BoardID    int16      `json:"board_id"`
	PostNo     int64      `json:"post_no"`
	ThreadID   int64      `json:"thread_id"`
	Category   string     `json:"category"`
	Reason     string     `json:"reason"`
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"created_at"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
}

// ModLogEntry is an anonymized, hash-chained public moderation audit record.
type ModLogEntry struct {
	ID        int64     `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	Action    string    `json:"action"`
	BoardSlug string    `json:"board_slug"`
	PostNo    int64     `json:"post_no,omitempty"`
	ThreadID  int64     `json:"thread_id,omitempty"`
	Reason    string    `json:"reason"`
	StaffTag  string    `json:"staff_tag"`
	PrevHash  string    `json:"prev_hash"`
	Hash      string    `json:"hash"`
}

// StaffUser is an isolated moderation/admin account.
type StaffUser struct {
	ID           int64     `json:"id"`
	Username     string    `json:"username"`
	Role         string    `json:"role"` // janitor, mod, gmod, admin
	PasswordHash string    `json:"-"`
	TOTPSecret   string    `json:"-"`
	TOTPEnabled  bool      `json:"totp_enabled"`
	BoardScope   string    `json:"board_scope,omitempty"`
	Disabled     bool      `json:"disabled"`
	CreatedAt    time.Time `json:"created_at"`
}

// Ban is a privacy-preserving blind-token ban.
type Ban struct {
	ID        int64     `json:"id"`
	TokenHash string    `json:"-"`     // HMAC blind token, never raw IP
	Scope     string    `json:"scope"` // board or global
	BoardSlug string    `json:"board_slug,omitempty"`
	Reason    string    `json:"reason"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
}

// Member is an optional zero-PII pseudonymous account linked by OIDC subject.
type Member struct {
	ID          int64     `json:"id"`
	Subject     string    `json:"-"` // OIDC sub from identity-desu
	Handle      string    `json:"handle"`
	DisplayName string    `json:"display_name,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// SearchResult is a matched post.
type SearchResult struct {
	BoardSlug  string    `json:"board_slug"`
	BoardTitle string    `json:"board_title"`
	ThreadID   int64     `json:"thread_id"`
	PostNo     int64     `json:"post_no"`
	Author     string    `json:"author"`
	BodyHTML   string    `json:"body_html"`
	MediaHash  string    `json:"media_hash,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}
