package api

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/events"
	"github.com/vizentro-labs/provost/internal/httpx"
)

type articleDTO struct {
	ID          uuid.UUID  `json:"id"`
	Slug        string     `json:"slug"`
	Title       string     `json:"title"`
	Summary     string     `json:"summary"`
	Body        string     `json:"body,omitempty"`
	Status      string     `json:"status"`
	Audience    string     `json:"audience"`
	Featured    bool       `json:"featured"`
	Category    *string    `json:"category"`
	Tags        []string   `json:"tags"`
	AuthorID    uuid.UUID  `json:"author_id"`
	Version     int        `json:"version"`
	PublishedAt *time.Time `json:"published_at"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

const articleCols = `a.id, a.slug, a.title, a.summary, a.body, a.status, a.audience, a.featured, a.category, a.tags, a.author_id, a.version, a.published_at, a.created_at, a.updated_at`

func scanArticle(r pgx.Row) (*articleDTO, error) {
	var a articleDTO
	err := r.Scan(&a.ID, &a.Slug, &a.Title, &a.Summary, &a.Body, &a.Status, &a.Audience, &a.Featured, &a.Category, &a.Tags, &a.AuthorID, &a.Version, &a.PublishedAt, &a.CreatedAt, &a.UpdatedAt)
	if a.Tags == nil {
		a.Tags = []string{}
	}
	return &a, err
}

// canEdit: staff holding kb:write. Everyone else only ever sees published articles.
func canEdit(p *auth.Principal) bool { return !p.IsRequester() && p.Has("kb:write") }

// visibleSQL is the visibility predicate for alias a, as parameters $1 (workspace) and $2 (editor?) $3 (requester?).
const visibleSQL = `a.workspace_id = $1 AND ($2 OR (a.status = 'published' AND (a.audience = 'all' OR NOT $3)))`

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func slugify(s string) string {
	s = strings.Trim(slugRe.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 80 {
		s = strings.Trim(s[:80], "-")
	}
	if s == "" {
		s = "article"
	}
	return s
}

var validSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,98}$`)

func cleanTags(in []string, f map[string]string) []string {
	out := []string{}
	if len(in) > 20 {
		f["tags"] = "at most 20 tags"
		return out
	}
	for _, t := range in {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" || len(t) > 40 {
			f["tags"] = "tags must be 1 to 40 characters"
			return out
		}
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// findArticle loads by id or slug, applying the caller's visibility.
func (s *Server) findArticle(r *http.Request, q db.Querier, p *auth.Principal, ref string, lock bool) (*articleDTO, error) {
	col := "a.slug"
	var arg any = ref
	if id, err := uuid.Parse(ref); err == nil {
		col, arg = "a.id", id
	}
	sql := `SELECT ` + articleCols + ` FROM kb_articles a WHERE ` + visibleSQL + ` AND ` + col + ` = $4`
	if lock {
		sql += ` FOR UPDATE OF a`
	}
	a, err := scanArticle(q.QueryRow(r.Context(), sql, p.WorkspaceID, canEdit(p), p.IsRequester(), arg))
	if err == pgx.ErrNoRows {
		return nil, httpx.NotFound("article")
	}
	return a, err
}

func (s *Server) getArticle(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	a, err := s.findArticle(r, s.pool, p, r.PathValue("ref"), false)
	if err != nil {
		return err
	}
	etag(w, a.Version)
	httpx.WriteJSON(w, 200, a)
	return nil
}

// listArticles: ?q= ranks by relevance (title weighs most); without q it is newest first
// with ?cursor paging. Also ?category=, ?tag=, and ?status= for editors.
func (s *Server) listArticles(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	cursor, limit, err := cursorParam(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	args := []any{p.WorkspaceID, canEdit(p), p.IsRequester()}
	where := visibleSQL
	add := func(cond string, v any) {
		args = append(args, v)
		where += " AND " + strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args)))
	}
	if st := q.Get("status"); st != "" {
		if !slices.Contains([]string{"draft", "published", "archived"}, st) {
			return httpx.BadRequest("status must be draft, published or archived")
		}
		add("a.status = ?", st)
	}
	if v := q.Get("category"); v != "" {
		add("a.category = ?", v)
	}
	if v := q.Get("tag"); v != "" {
		add("? = ANY(a.tags)", strings.ToLower(v))
	}
	if q.Get("featured") == "true" {
		where += " AND a.featured"
	}
	order := "a.id DESC"
	sel := articleCols
	if term := strings.TrimSpace(q.Get("q")); term != "" {
		if len(term) > 200 {
			return httpx.BadRequest("q is at most 200 characters")
		}
		if q.Get("match") == "any" { // suggestions as someone types: any word may match
			term = strings.Join(strings.Fields(term), " or ")
		}
		args = append(args, term)
		n := strconv.Itoa(len(args))
		where += " AND a.tsv @@ websearch_to_tsquery('simple', $" + n + ")"
		order = "ts_rank(a.tsv, websearch_to_tsquery('simple', $" + n + ")) DESC, a.id DESC"
		cursor = nil // ranked results are not cursor-paged: refine the query instead
	} else if cursor != nil {
		add("a.id < ?", *cursor)
	}
	args = append(args, limit+1)
	rows, err := s.pool.Query(r.Context(), `SELECT `+sel+` FROM kb_articles a WHERE `+where+` ORDER BY `+order+` LIMIT $`+strconv.Itoa(len(args)), append([]any{db.PlanEachTime}, args...)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []*articleDTO{}
	for rows.Next() {
		a, err := scanArticle(rows)
		if err != nil {
			return err
		}
		a.Body = "" // list views omit the body
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	page := httpx.Page[*articleDTO]{Data: out}
	if len(out) > limit {
		page.Data = out[:limit]
		if q.Get("q") == "" {
			page.NextCursor = out[limit-1].ID.String()
		}
	}
	httpx.WriteJSON(w, 200, page)
	return nil
}

type articleInput struct {
	Title    *string   `json:"title"`
	Slug     *string   `json:"slug"`
	Summary  *string   `json:"summary"`
	Body     *string   `json:"body"`
	Audience *string   `json:"audience"`
	Featured *bool     `json:"featured"`
	Category *string   `json:"category"`
	Tags     *[]string `json:"tags"`
}

func (in *articleInput) check(f map[string]string, creating bool) {
	if in.Title != nil && (strings.TrimSpace(*in.Title) == "" || len(*in.Title) > 200) {
		f["title"] = "required, at most 200 characters"
	}
	if creating && in.Title == nil {
		f["title"] = "required"
	}
	if in.Body != nil && (strings.TrimSpace(*in.Body) == "" || len(*in.Body) > 200000) {
		f["body"] = "required, at most 200000 characters"
	}
	if creating && in.Body == nil {
		f["body"] = "required"
	}
	if in.Summary != nil && len(*in.Summary) > 1000 {
		f["summary"] = "at most 1000 characters"
	}
	if in.Audience != nil && *in.Audience != "all" && *in.Audience != "staff" {
		f["audience"] = "must be all or staff"
	}
	if in.Category != nil && len(*in.Category) > 100 {
		f["category"] = "at most 100 characters"
	}
	if in.Slug != nil && !validSlug.MatchString(*in.Slug) {
		f["slug"] = "lowercase letters, digits and hyphens, at most 99 characters"
	}
}

func (s *Server) createArticle(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if !canEdit(p) {
		return httpx.Forbidden("writing knowledge articles needs the kb:write scope")
	}
	var in articleInput
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	f := map[string]string{}
	in.check(f, true)
	tags := []string{}
	if in.Tags != nil {
		tags = cleanTags(*in.Tags, f)
	}
	if len(f) > 0 {
		return httpx.Invalid(f)
	}
	slug := slugify(*in.Title)
	explicit := in.Slug != nil
	if explicit {
		slug = *in.Slug
	}
	str := func(v *string, def string) string {
		if v == nil {
			return def
		}
		return *v
	}
	var out *articleDTO
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		id := uuid.Must(uuid.NewV7())
		if in.Featured != nil && *in.Featured {
			if err := s.checkFeaturedRoom(r, tx, p, uuid.Nil); err != nil {
				return err
			}
		}
		for attempt := 0; ; attempt++ {
			candidate := slug
			if attempt > 0 {
				candidate = slug + "-" + strconv.Itoa(attempt+1)
			}
			tag, err := tx.Exec(r.Context(), `
				INSERT INTO kb_articles (id, workspace_id, slug, title, summary, body, audience, category, tags, author_id, featured)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) ON CONFLICT (workspace_id, slug) DO NOTHING`,
				id, p.WorkspaceID, candidate, strings.TrimSpace(*in.Title), str(in.Summary, ""), *in.Body, str(in.Audience, "all"), in.Category, tags, p.UserID, in.Featured != nil && *in.Featured)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 1 {
				break
			}
			if explicit {
				return httpx.Conflict("already_exists", "an article with this slug already exists")
			}
			if attempt > 50 {
				return httpx.Conflict("already_exists", "could not find a free slug")
			}
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO kb_article_versions (article_id, version, title, summary, body, editor_id)
			SELECT id, 1, title, summary, body, $2 FROM kb_articles WHERE id=$1`, id, p.UserID); err != nil {
			return err
		}
		var err error
		if out, err = scanArticle(tx.QueryRow(r.Context(), `SELECT `+articleCols+` FROM kb_articles a WHERE a.id=$1`, id)); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "kb.article_created", EntityType: "kb_article", EntityID: &id,
			Data: map[string]any{"slug": out.Slug, "title": out.Title}})
	})
	if err != nil {
		return err
	}
	etag(w, out.Version)
	httpx.WriteJSON(w, 201, out)
	return nil
}

func (s *Server) patchArticle(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if !canEdit(p) {
		return httpx.Forbidden("editing knowledge articles needs the kb:write scope")
	}
	var in articleInput
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.Slug != nil {
		return httpx.Invalid(map[string]string{"slug": "the slug is permanent so links keep working"})
	}
	f := map[string]string{}
	in.check(f, false)
	var tags []string
	if in.Tags != nil {
		tags = cleanTags(*in.Tags, f)
	}
	if len(f) > 0 {
		return httpx.Invalid(f)
	}
	want, err := ifMatch(r)
	if err != nil {
		return err
	}
	var out *articleDTO
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		cur, err := s.findArticle(r, tx, p, r.PathValue("ref"), true)
		if err != nil {
			return err
		}
		if want > 0 && want != cur.Version {
			return httpx.NewError(412, "version_mismatch", "the article changed since you read it; refetch and retry")
		}
		if in.Title != nil {
			cur.Title = strings.TrimSpace(*in.Title)
		}
		if in.Summary != nil {
			cur.Summary = *in.Summary
		}
		if in.Body != nil {
			cur.Body = *in.Body
		}
		if in.Audience != nil {
			cur.Audience = *in.Audience
		}
		if in.Category != nil {
			cur.Category = in.Category
		}
		if in.Featured != nil {
			if *in.Featured && !cur.Featured {
				if err := s.checkFeaturedRoom(r, tx, p, cur.ID); err != nil {
					return err
				}
			}
			cur.Featured = *in.Featured
		}
		if in.Tags != nil {
			cur.Tags = tags
		}
		if out, err = scanArticle(tx.QueryRow(r.Context(), `
			UPDATE kb_articles a SET title=$3, summary=$4, body=$5, audience=$6, category=$7, tags=$8, featured=$9, version=version+1, updated_at=now()
			WHERE a.workspace_id=$1 AND a.id=$2 RETURNING `+articleCols, p.WorkspaceID, cur.ID, cur.Title, cur.Summary, cur.Body, cur.Audience, cur.Category, cur.Tags, cur.Featured)); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO kb_article_versions (article_id, version, title, summary, body, editor_id) VALUES ($1,$2,$3,$4,$5,$6)`,
			out.ID, out.Version, out.Title, out.Summary, out.Body, p.UserID); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "kb.article_updated", EntityType: "kb_article", EntityID: &out.ID,
			Data: map[string]any{"slug": out.Slug, "version": out.Version}})
	})
	if err != nil {
		return err
	}
	etag(w, out.Version)
	httpx.WriteJSON(w, 200, out)
	return nil
}

// setArticleStatus implements publish, unpublish (back to draft) and archive.
func (s *Server) setArticleStatus(to string) handler {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		if !canEdit(p) {
			return httpx.Forbidden("this needs the kb:write scope")
		}
		var out *articleDTO
		err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
			cur, err := s.findArticle(r, tx, p, r.PathValue("ref"), true)
			if err != nil {
				return err
			}
			if cur.Status == to {
				return httpx.Conflict("no_change", "the article is already "+to)
			}
			if out, err = scanArticle(tx.QueryRow(r.Context(), `
				UPDATE kb_articles a SET status=$3, published_at = CASE WHEN $3 = 'published' THEN now() ELSE published_at END, updated_at=now()
				WHERE a.workspace_id=$1 AND a.id=$2 RETURNING `+articleCols, p.WorkspaceID, cur.ID, to)); err != nil {
				return err
			}
			if err := audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "kb.article_" + to, EntityType: "kb_article", EntityID: &out.ID,
				Data: map[string]any{"slug": out.Slug, "from": cur.Status}}); err != nil {
				return err
			}
			if to == "published" && out.Audience == "all" {
				return events.EmitBy(r.Context(), tx, p.WorkspaceID, "kb.article_published", "kb_article", out.ID,
					map[string]any{"id": out.ID, "slug": out.Slug, "title": out.Title, "summary": out.Summary}, &p.UserID, nil)
			}
			return nil
		})
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, 200, out)
		return nil
	}
}

func (s *Server) articleVersions(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if !canEdit(p) {
		return httpx.Forbidden("version history needs the kb:write scope")
	}
	a, err := s.findArticle(r, s.pool, p, r.PathValue("ref"), false)
	if err != nil {
		return err
	}
	rows, err := s.pool.Query(r.Context(), `SELECT version, title, summary, body, editor_id, created_at FROM kb_article_versions WHERE article_id=$1 ORDER BY version DESC`, a.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	type ver struct {
		Version   int       `json:"version"`
		Title     string    `json:"title"`
		Summary   string    `json:"summary"`
		Body      string    `json:"body"`
		EditorID  uuid.UUID `json:"editor_id"`
		CreatedAt time.Time `json:"created_at"`
	}
	out := []ver{}
	for rows.Next() {
		var v ver
		if err := rows.Scan(&v.Version, &v.Title, &v.Summary, &v.Body, &v.EditorID, &v.CreatedAt); err != nil {
			return err
		}
		out = append(out, v)
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return rows.Err()
}

func (s *Server) deleteArticle(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	a, err := s.findArticle(r, s.pool, p, r.PathValue("ref"), false)
	if err != nil {
		return err
	}
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `DELETE FROM kb_articles WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, a.ID); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "kb.article_deleted", EntityType: "kb_article", EntityID: &a.ID, Data: map[string]any{"slug": a.Slug, "title": a.Title}})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

// ------------------------------------------------------------- ticket links

// suggestArticles searches the knowledge base with the ticket's own title and description.
func (s *Server) suggestArticles(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	t, err := s.tickets.Get(r.Context(), p, r.PathValue("ref"))
	if err != nil {
		return err
	}
	term := t.Title
	rows, err := s.pool.Query(r.Context(), `
		SELECT `+articleCols+` FROM kb_articles a
		WHERE `+visibleSQL+` AND a.tsv @@ websearch_to_tsquery('simple', $4)
		ORDER BY ts_rank(a.tsv, websearch_to_tsquery('simple', $4)) DESC, a.id DESC LIMIT 5`,
		db.PlanEachTime, p.WorkspaceID, canEdit(p), p.IsRequester(), strings.Join(strings.Fields(term), " or "))
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []*articleDTO{}
	for rows.Next() {
		a, err := scanArticle(rows)
		if err != nil {
			return err
		}
		a.Body = ""
		out = append(out, a)
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return rows.Err()
}

func (s *Server) linkArticle(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if p.IsRequester() {
		return httpx.Forbidden("only staff can link articles to tickets")
	}
	var in struct {
		ArticleID uuid.UUID `json:"article_id"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	t, err := s.tickets.Get(r.Context(), p, r.PathValue("ref"))
	if err != nil {
		return err
	}
	a, err := s.findArticle(r, s.pool, p, in.ArticleID.String(), false)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(r.Context(), `INSERT INTO ticket_kb_links (workspace_id, ticket_id, article_id, linked_by) VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`,
		p.WorkspaceID, t.ID, a.ID, p.UserID)
	if err != nil {
		return err
	}
	a.Body = ""
	httpx.WriteJSON(w, 201, a)
	return nil
}

func (s *Server) unlinkArticle(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if p.IsRequester() {
		return httpx.Forbidden("only staff can unlink articles")
	}
	aid, err := pathUUID(r, "article_id")
	if err != nil {
		return err
	}
	t, err := s.tickets.Get(r.Context(), p, r.PathValue("ref"))
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(r.Context(), `DELETE FROM ticket_kb_links WHERE workspace_id=$1 AND ticket_id=$2 AND article_id=$3`, p.WorkspaceID, t.ID, aid); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

// ticketArticles lists the articles linked to a ticket (what the requester can see of them).
func (s *Server) ticketArticles(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	t, err := s.tickets.Get(r.Context(), p, r.PathValue("ref"))
	if err != nil {
		return err
	}
	rows, err := s.pool.Query(r.Context(), `
		SELECT `+articleCols+` FROM ticket_kb_links l JOIN kb_articles a ON a.id = l.article_id
		WHERE `+visibleSQL+` AND l.ticket_id = $4 ORDER BY l.created_at`, p.WorkspaceID, canEdit(p), p.IsRequester(), t.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []*articleDTO{}
	for rows.Next() {
		a, err := scanArticle(rows)
		if err != nil {
			return err
		}
		a.Body = ""
		out = append(out, a)
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return rows.Err()
}

// maxFeatured keeps the "useful links" beside the forms short enough to read.
const maxFeatured = 8

func (s *Server) checkFeaturedRoom(r *http.Request, q db.Querier, p *auth.Principal, except uuid.UUID) error {
	var n int
	if err := q.QueryRow(r.Context(), `SELECT count(*) FROM kb_articles WHERE workspace_id=$1 AND featured AND id <> $2`, p.WorkspaceID, except).Scan(&n); err != nil {
		return err
	}
	if n >= maxFeatured {
		return httpx.Invalid(map[string]string{"featured": fmt.Sprintf("at most %d articles can be featured; unfeature one first", maxFeatured)})
	}
	return nil
}
