# Frontend spec (TSWIR.ORG retro RTL imageboard)

Create files ONLY under `web/`:
- `web/templates/base.html`, `home.html`, `board.html`, `catalog.html`, `thread.html`, `modlog.html`, `staff_login.html`, `staff_queue.html`, `rules.html`, `search.html`, `error.html`
- `web/static/app.css`, `web/static/app.js`
No external CDNs/fonts/scripts/images. Inline emoji/CSS gradients/SVG are fine. All UI text Arabic (Darija where natural), RTL `dir="rtl" lang="ar"`.

## Design to recreate faithfully
- Body bg `#9db8d6`, Tahoma/Arial 13px, `.page` width 1000px centered white with blue side borders, responsive <=1000px.
- Topbar blue gradient `#2f7ff0→#1158c8`, white text. Right: clock `<span id="clock">` updated by JS in Moroccan Arabic e.g. `السبت 24 ماي - 14:37` (days الأحد..السبت, months يناير فبراير مارس أبريل ماي يونيو يوليوز غشت شتنبر أكتوبر نونبر دجنبر). Left auth links: if `.Member` show `👤 {{.Member.DisplayName}}` + logout form (`POST /auth/member/logout` with csrf) else `✎ سجّل` -> `/auth/member/login?prompt=create` and `🔑 دخّل` -> `/auth/member/login?prompt=login`. If `.IsStaff` show `🛡 الإشراف` -> `/staff/queue`.
- Header: CSS yellow smiley (open eye + wink, tongue, ✌️), wordmark `TSWIR.ORG` bold italic gradient yellow→orange→dark-red with text-stroke, tagline `صور ، ضحَك ، و كلام زوين !`; filmstrip on other side (dark strip, 4 white-bordered slots with CSS gradients/emoji, pins).
- Nav blue gradient active orange on home: 🏠 الصُفحة الرئيسيّة `/`; ⭐ صورٌ جديدَة `/#latest`; 📋 أحدث المشاركات `/#latest`; 👁 أكثرُ مُشاهدة `/#latest`; ⬆️ أرسل صورَة `/b/`; 📒 قوانين `/rules`; ✉️ اتصل بنا `/rules#contact`.
- Two columns: main content (order 1) + sidebar 240px (order 2). Sidebar panels: blue header `عفاك حمّل الصورة` with upload button `⬆️ حمّل صورَة` -> `/b/`; panel `قلّب` with search form GET `/search` inputs `q` and optional hidden `board`; green header `التصنيفات` listing `.Boards` with 📁 and `(N)` counts (`.ActiveThreadCount` or `.PostCount`); purple header `إحصائيات` table with صور فالموقع `.Stats.ImagesTotalFmt`, مشاركات اليوم `.Stats.PostsTodayFmt`, مشاركات `.Stats.TotalPosts`, متصلين الآن `.Stats.OnlineNow`.
- Footer: links الصفحة الرئيسية، صور جديدة، أرسل صورة، أكثر مشاهدة، قوانين، اتصل بنا | help; `© 2003-2026 TSWIR.ORG`; W3C XHTML/CSS badges.

## Go template contract
`base.html` is parsed with each page template. Each page defines `{{define "content"}}...{{end}}`. Base renders `<html>`, `<head>` (meta from `.Meta.Title`, `.Meta.Description`, `.Meta.Canonical`, CSS `/static/app.css?v={{.StaticVersion}}`), header/nav/sidebar when `.Boards` present (or always render sidebar if `.Boards`), `.Flash` alert, `{{template "content" .}}`, footer, JS `/static/app.js?v={{.StaticVersion}}` defer. Assume these fields exist on page data (same names on every page):

```
Meta{Title,Description,Canonical}
Member *MemberView{Handle,DisplayName}   // nil if anonymous
IsStaff bool
CSRFToken string
Flash string
StaticVersion string
Boards []BoardView{Slug,TitleAr,DescriptionAr,DefaultAnon,ActiveThreadCount,PostCount,IsNSFW,EnablePosterID,ImageRequiredOP}
Stats StatsView{ImagesTotal,PostsToday,ActivePeople,TotalThreads,TotalPosts,OnlineNow,ImagesTotalFmt,PostsTodayFmt,ActivePeopleFmt}
```

`home.html`: data also has `Threads []ThreadView`, `WelcomeTitle`, `WelcomeSub`, `WelcomeCTA`.
- Welcome banner: dashed blue box, title `مرحبا بك في TSWIR.ORG !`, sub text emphasizing anonymous free speech: كلشي هنا Charmol — هدر بحرية و شارك صورك بلا تسجيل, CTA link to `/b/` `دخل و بدا النقاش دابا!`, wave smiley.
- Section header `أحدث المشاركات` (with `»»`), list `.Threads`: each `.post` card = thumb `.Media.ThumbURL` linking to `/{BoardSlug}/thread/{ID}` (or placeholder if no media), `.info` with `.Subject` (or `بلا عنوان`) link + 📷, meta: التصنيف -> `.BoardSlug` / `.BoardTitle`, من طرف -> `.OP.AuthorName`, time -> `.OP.TimeAgo`, مشاهدات `.ViewCount` | تعليقات `.ReplyCount`; cream `.comments` box listing `.LastReplies` (each `<b>{{.AuthorName}}</b> {{.BodyHTML}}`), bottom link `[ علّق هنا ]` to thread. Footer link `« شوف المزيد من المشاركات` -> `/b/`.
- `/latest` anchor on section.

`board.html` and `catalog.html` share data: `.Board BoardView`, `.Threads []ThreadView`, `.Page int`, `.TotalPages int`, `.PrevURL`, `.NextURL`, `.Catalog bool`, and new-thread form fields: `.PowChallenge`, `.PowDifficulty`, `.PowExpires`, `.PowSig`, `.CaptchaToken`, `.CaptchaQuestion`, `.FormSubject`, `.FormName`, `.FormBody`, `.FormError`, and `.PostAction` (string, e.g. `/{slug}/threads`).
- Board page: title board.TitleAr, description, form (collapsible `<details class="new-thread">` summary `✍️ بدا موضوع جديد`, fields: `name` placeholder `Charmol` maxlength 48 label الإسم (اختياري), `subject` الموضوع, `comment` textarea التعليق, `file` file input accept `image/jpeg,image/png,image/webp,image/gif`, spoiler checkbox, hidden `csrf_token`, hidden pow/captcha fields, `captcha_answer` input with label `.CaptchaQuestion`, submit button `أرسل الموضوع`), error `.FormError`. Then thread cards similar to home (OP + preview of `.LastReplies`, link `[ رد ]` to thread). Catalog: grid of cards (thumb 200px, subject, reply/image counts, last reply time) with link to thread; also pagination prev/next and link `عرض عادي` / `الكتالوج`.
- Every thread card / form uses `ThreadView`: `{ID, BoardSlug, BoardTitle, Subject, DefaultAnon, OP PostView, ReplyCount, ImageCount int, ViewCount int64, IsSticky, IsLocked bool, CreatedAt, BumpedAt, LastReplies []PostView}`.
- `PostView`: `{PostNo int64, ThreadID int64, BoardSlug string, IsOP bool, AuthorName, Tripcode, VerifiedHandle, PosterID, Subject, BodyHTML, OriginalFilename, TimeAgo string, CreatedAt time.Time, Media *MediaView, IsSpoilerImg, IsDeleted, CanDelete bool}`; `MediaView`: `{Hash, FullURL, ThumbURL string, Width, Height, ThumbWidth, ThumbHeight, SizeBytes int, IsVideo bool}`. FullURL/ThumbURL already set by server.
- Use `{{if .Tripcode}}<span class="trip">{{.Tripcode}}</span>{{end}}`, `{{if .PosterID}}<span class="pid">ID: {{.PosterID}}</span>{{end}}`, `{{if .VerifiedHandle}}<span class="verified">✔ {{.VerifiedHandle}}</span>{{end}}`.
- If `.CanDelete`: small form POST `/{BoardSlug}/post/{{PostNo}}/delete` with hidden `csrf_token`, button `حذف`.

`thread.html`: data has `.Board`, `.Thread`, `.Posts []PostView` (OP is first / separately rendered), `.Backlinks map[int64][]int64`, plus all new-thread/reply form fields above with `.PostAction` = `/{slug}/thread/{id}/reply`, `.ReplyError`. Render OP large (subject, media with expand link, author/meta/body), then replies numbered (`No.123` anchor `id="p123"`), each with checkbox/quote link `>>123` for JS quoting, media thumb, delete if allowed, backlink line `ردود: >>124 >>125` from `.Backlinks`. Reply form at bottom (`أضف رد`), fields name, comment, file, spoiler, `sage` checkbox (رفع بلا bump / sage), captcha/pow hidden, submit `أرسل الرد`. Show lock notice if `.Thread.IsLocked` and hide form. Auto-update script: thread page includes `data-sse-url="/api/v1/live/{{.Board.Slug}}/thread/{{.Thread.ID}}"` on `#thread` container and hidden `data-reply-count="{{.Thread.ReplyCount}}"`.

`modlog.html`: `.Entries []ModLogEntryView{CreatedAtText,Action,BoardSlug,PostNo,Reason,StaffTag,Hash}` table.
`staff_login.html`: `.Error`, form POST `/staff/login` fields `username`, `password`, `totp`, `csrf_token`.
`staff_queue.html`: `.Reports []ReportView{ID,BoardSlug,PostNo,ThreadID,Category,Reason,Status,CreatedAtText}`, `.StaffRole`, `.StaffUsername`, `.Boards`; forms POST `/staff/action` hidden `csrf_token` with `action` (delete, delete_file, lock, unlock, sticky, unsticky, resolve_report, ban), `board`, `post_no`, `thread_id`, `report_id`, `reason`; link `/modlog`.
`rules.html`: static Arabic rules (hard lines: illegal/CSAM, doxxing, spam/raids; everything else free speech) + `#contact` contact section; free expression emphasis.
`search.html`: `.Query`, `.BoardSlug`, `.Results []SearchResultView{BoardSlug,BoardTitle,ThreadID,PostNo,Author,BodyHTML,TimeAgo}`; search form.
`error.html`: `.Code`, `.Message`, link home.

## Forms / JS contract
Posting forms (`enctype="multipart/form-data"`) fields:
`csrf_token`, `name`, `subject` (thread only), `comment`, `file`, `spoiler`, `sage` (reply only), and hidden PoW: `pow_challenge`=`{{.PowChallenge}}`, `pow_difficulty`=`{{.PowDifficulty}}`, `pow_expires`=`{{.PowExpires}}`, `pow_sig`=`{{.PowSig}}`, plus `pow_nonce` (empty, filled by JS), and captcha: `captcha_token`=`{{.CaptchaToken}}`, `captcha_answer` text input (question shown as `.CaptchaQuestion`).
JS (`web/static/app.js`, vanilla, defer, no eval, CSP-safe):
1. Arabic clock updater every second for `#clock`.
2. PoW solver: on submit of forms with `[name=pow_challenge]`, if `[name=pow_nonce]` empty, preventDefault, disable button, find smallest nonce (0..) where `crypto.subtle.digest("SHA-256", TextEncoder(challenge + ":" + nonce))` hex starts with `difficulty` zeros (hex), set nonce, re-submit. If no `crypto.subtle` let captcha path work.
3. Quote insertion: clicking `a[data-quote]` appends `>>N\n` to `textarea[name=comment]` in reply form and focuses it.
4. Spoiler toggle `.spoiler-btn` shows `.spoiler-img`.
5. Inline image expand: clicking `.expand-btn` toggles `.expanded` on media box.
6. Quick reply button `[data-scroll-reply]` scrolls to reply form.
7. Hover quote preview: on hover `a.quotelink[href^="#p"]`, if target post exists on page show floating preview of its `.post-body`; hide on leave.
8. SSE: if `#thread[data-sse-url]` exists, use EventSource; on `update` event parse JSON `{reply_count}`; if differs from data-reply-count, set location.reload() (debounced).
Keep CSS retro beautiful and complete for all above classes.
