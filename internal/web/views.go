package web

import (
	"html/template"
	"time"
)

type Meta struct {
	Title       string
	Description string
	Canonical   string
	OGImage     string
	OGType      string
	NoIndex     bool
}

type MemberView struct {
	Handle      string
	DisplayName string
}

type MediaView struct {
	Hash        string
	FullURL     string
	ThumbURL    string
	Width       int
	Height      int
	ThumbWidth  int
	ThumbHeight int
	SizeBytes   int
	SizeText    string
	Dimensions  string
	IsVideo     bool
}

type PostView struct {
	PostNo           int64
	ThreadID         int64
	BoardSlug        string
	IsOP             bool
	AuthorName       string
	Tripcode         string
	VerifiedHandle   string
	PosterID         string
	Subject          string
	BodyHTML         template.HTML
	OriginalFilename string
	TimeAgo          string
	CreatedAt        time.Time
	Media            *MediaView
	IsSpoilerImg     bool
	IsDeleted        bool
	CanDelete        bool
}

type ThreadView struct {
	ID          int64
	BoardSlug   string
	BoardTitle  string
	Subject     string
	DefaultAnon string
	OP          PostView
	ReplyCount  int
	ImageCount  int
	ViewCount   int64
	IsSticky    bool
	IsLocked    bool
	CreatedAt   time.Time
	BumpedAt    time.Time
	LastReplies []PostView
}

type BoardView struct {
	Slug              string
	TitleAr           string
	DescriptionAr     string
	DefaultAnon       string
	ActiveThreadCount int
	PostCount         int64
	IsNSFW            bool
	EnablePosterID    bool
	ImageRequiredOP   bool
}

type StatsView struct {
	ImagesTotal     int64
	PostsToday      int64
	ActivePeople    int64
	TotalThreads    int64
	TotalPosts      int64
	OnlineNow       int
	ImagesTotalFmt  string
	PostsTodayFmt   string
	ActivePeopleFmt string
}

type baseData struct {
	Meta          Meta
	Member        *MemberView
	IsStaff       bool
	CSRFToken     string
	Flash         string
	StaticVersion string
	Boards        []BoardView
	Stats         StatsView
	StaffUsername string
	StaffRole     string
	ActiveBoard   string
	Narrow        bool
}

type HomeData struct {
	baseData
	Threads      []ThreadView
	WelcomeTitle string
	WelcomeSub   string
	WelcomeCTA   string
}

type BoardData struct {
	baseData
	Board           BoardView
	Threads         []ThreadView
	Page            int
	TotalPages      int
	PrevURL         string
	NextURL         string
	Catalog         bool
	PostAction      string
	PowChallenge    string
	PowDifficulty   int
	PowExpires      int64
	PowSig          string
	CaptchaToken    string
	CaptchaQuestion string
	FormSubject     string
	FormName        string
	FormBody        string
	FormError       string
	ReplyError      string
}

type ReplyData struct {
	Post      PostView
	Backlinks []int64
	CSRFToken string
}

type ThreadData struct {
	baseData
	Board           BoardView
	Thread          ThreadView
	Posts           []PostView
	RepliesHTML     template.HTML
	Backlinks       map[int64][]int64
	PostAction      string
	PowChallenge    string
	PowDifficulty   int
	PowExpires      int64
	PowSig          string
	CaptchaToken    string
	CaptchaQuestion string
	FormSubject     string
	FormName        string
	FormBody        string
	FormError       string
	ReplyError      string
}

type ModLogEntryView struct {
	CreatedAtText string
	Action        string
	BoardSlug     string
	PostNo        int64
	Reason        string
	StaffTag      string
	Hash          string
}

type ModLogData struct {
	baseData
	Entries []ModLogEntryView
}

type ReportView struct {
	ID            int64
	BoardSlug     string
	PostNo        int64
	ThreadID      int64
	Category      string
	Reason        string
	Status        string
	CreatedAtText string
	PostAuthor    string
	PostBody      template.HTML
	Media         *MediaView
}

type StaffLoginData struct {
	baseData
	Error      string
	NeedsSetup bool
}

type StaffQueueData struct {
	baseData
	Reports []ReportView
}

type RulesData struct {
	baseData
}

type SearchResultView struct {
	BoardSlug  string
	BoardTitle string
	ThreadID   int64
	PostNo     int64
	Author     string
	BodyHTML   template.HTML
	TimeAgo    string
}

type SearchData struct {
	baseData
	Query     string
	BoardSlug string
	Results   []SearchResultView
}

type ErrorData struct {
	baseData
	Code    int
	Message string
}
