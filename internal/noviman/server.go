package noviman

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
)

//go:embed templates/*.html assets
var files embed.FS

type Server struct {
	*Store
	mux    *http.ServeMux
	views  *template.Template
	mu     sync.Mutex
	limits map[string]window
	sweep  time.Time
}
type window struct {
	until time.Time
	count int
}
type call struct {
	queries
	s                   *Server
	w                   http.ResponseWriter
	r                   *http.Request
	user, session, form Row
	uid                 int64
	api                 bool
	status              int
	name                string
}
type endpoint func(*call) any
type redirect string
type fileBody struct {
	data []byte
	mime string
}

func token() string {
	var b [32]byte
	_, e := rand.Read(b[:])
	check(e)
	return hex.EncodeToString(b[:])
}
func digest(s string) string { b := sha256.Sum256([]byte(s)); return hex.EncodeToString(b[:]) }
func faNumber(value any) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return '۰' + (r - '0')
		}
		if r == '.' {
			return '٫'
		}
		return r
	}, str(value))
}

func NewServer(s *Store) *Server {
	srv := &Server{Store: s, mux: http.NewServeMux(), limits: map[string]window{}}
	funcs := template.FuncMap{"fa": faNumber, "passwordHelp": func() string { return passwordHelp }, "eqs": func(a, b any) bool { return str(a) == str(b) }, "hasQuery": func(q url.Values, k string, v any) bool { return slices.Contains(q[k], str(v)) }, "dict": func(kv ...any) Row {
		r := Row{}
		for i := 0; i+1 < len(kv); i += 2 {
			r[str(kv[i])] = kv[i+1]
		}
		return r
	}}
	srv.views = template.Must(template.New("").Funcs(funcs).ParseFS(files, "templates/*.html"))
	assets, e := fs.Sub(files, "assets")
	check(e)
	// Only embedded public files are shared-cacheable. Deny directory listings.
	assetHandler := http.FileServerFS(assets)
	etags := map[string]string{}
	check(fs.WalkDir(assets, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := fs.ReadFile(assets, name)
		if err != nil {
			return err
		}
		etags["/"+name] = fmt.Sprintf(`"%x"`, sha256.Sum256(body))
		return nil
	}))
	srv.mux.Handle("GET /assets/", http.StripPrefix("/assets", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tag, ok := etags[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("ETag", tag)
		w.Header().Set("Cache-Control", "public, max-age=300, s-maxage=3600, stale-while-revalidate=60")
		assetHandler.ServeHTTP(w, r)
	})))
	srv.apiRoutes()
	srv.webRoutes()
	return srv
}
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'self'; form-action 'self'")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	w.Header().Set("X-Frame-Options", "DENY")
	s.mux.ServeHTTP(w, r)
}
func (s *Server) rate(key string, max int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := time.Now()
	if n.After(s.sweep) {
		for k, v := range s.limits {
			if !v.until.After(n) {
				delete(s.limits, k)
			}
		}
		s.sweep = n.Add(time.Minute)
	}
	v := s.limits[key]
	if !v.until.After(n) {
		v = window{until: n.Add(time.Minute)}
	}
	v.count++
	s.limits[key] = v
	require(v.count <= max, 429, "کمی بعد دوباره تلاش کنید")
}
func (s *Server) route(pattern, name, access string, limit int, fn endpoint) {
	s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		c := &call{queries: queries{r.Context(), s.DB}, s: s, w: w, r: r, api: strings.HasPrefix(r.URL.Path, "/api/"), status: 200, name: name}
		defer func() {
			if v := recover(); v != nil {
				code, msg := 500, "خطای داخلی سرور"
				if e, ok := v.(failure); ok {
					code, msg = e.status, e.message
				} else if e, ok := v.(error); ok && duplicate(e) {
					code, msg = 409, "این مقدار قبلاً ثبت شده است"
				} else {
					// PostgreSQL errors may carry private values and the request
					// may contain signed paths. Log only the route and error class.
					var pg *pgconn.PgError
					if e, ok := v.(error); ok && errors.As(e, &pg) {
						log.Printf("%s: postgres %s", name, pg.Code)
					} else {
						log.Printf("%s: internal error (%T)", name, v)
					}
				}
				if code == 429 || code == 503 {
					w.Header().Set("Retry-After", "60")
				}
				if c.api {
					writeJSON(w, code, Row{"message": msg})
				} else {
					http.Error(w, msg, code)
				}
			}
		}()
		if limit > 0 {
			s.rate(name+"/"+s.Config.TrustedProxies.clientIP(r), limit)
		}
		c.loadSession()
		if access != "public" && c.uid == 0 {
			if !c.api {
				http.Redirect(w, r, "/login", 303)
				return
			}
			panic(failure{401, "ورود لازم است"})
		}
		switch access {
		case "admin", "comments", "series", "tickets":
			require(c.can(access), 403, "دسترسی مجاز نیست")
		}
		if access == "publisher" && c.user["role"] != "admin" {
			require(c.find("SELECT group_id FROM group_user WHERE user_id=$1 LIMIT 1", c.uid) != nil, 403, "دسترسی مجاز نیست")
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			c.readInput()
			if r.MultipartForm != nil {
				defer r.MultipartForm.RemoveAll()
			}
			if !c.api {
				v := str(c.form["_token"])
				if v == "" {
					v = r.Header.Get("X-CSRF-TOKEN")
				}
				require(c.session != nil && v != "" && subtle.ConstantTimeCompare([]byte(v), []byte(str(c.session["csrf"]))) == 1, 403, "فرم منقضی شده است")
			}
		}
		out := fn(c)
		switch v := out.(type) {
		case panelRedirect:
			w.Header().Set("Location", string(v))
			w.WriteHeader(http.StatusTemporaryRedirect)
		case redirect:
			http.Redirect(w, r, string(v), 303)
		case fileBody:
			w.Header().Set("Content-Type", v.mime)
			w.WriteHeader(c.status)
			_, _ = w.Write(v.data)
		default:
			if c.api {
				if out == nil {
					w.WriteHeader(204)
				} else {
					writeJSON(w, c.status, v)
				}
			} else if out == nil {
				http.Redirect(w, r, c.back(), 303)
			} else {
				c.render(out.(Row))
			}
		}
	})
}
func duplicate(e error) bool {
	var pgErr *pgconn.PgError
	return errors.As(e, &pgErr) && pgErr.Code == "23505"
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	b, e := json.Marshal(v)
	check(e)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}
func (c *call) back() string {
	u, e := url.Parse(c.r.Referer())
	if e == nil && u.Host == c.r.Host && strings.HasPrefix(u.Path, "/") && !strings.HasPrefix(u.Path, "//") {
		return u.RequestURI()
	}
	return "/"
}
func (c *call) atomic(fn func()) {
	old := c.queries
	defer func() { c.queries = old }()
	c.s.transaction(c.ctx, func(q queries) { c.queries = q; fn() })
}
func (c *call) readInput() {
	r := c.r
	r.Body = http.MaxBytesReader(c.w, r.Body, 4<<20)
	c.form = Row{}
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	switch kind {
	case "application/json":
		d := json.NewDecoder(r.Body)
		d.UseNumber()
		require(d.Decode(&c.form) == nil && c.form != nil, 422, "JSON نامعتبر")
		var extra any
		require(d.Decode(&extra) == io.EOF, 422, "JSON نامعتبر")
	case "multipart/form-data", "application/x-www-form-urlencoded", "":
		var err error
		if kind == "multipart/form-data" {
			err = r.ParseMultipartForm(4 << 20)
		} else {
			err = r.ParseForm()
		}
		require(err == nil, 422, "فرم نامعتبر")
		for k, v := range r.PostForm {
			if strings.HasSuffix(k, "[]") {
				c.form[strings.TrimSuffix(k, "[]")] = v
			} else {
				c.form[k] = v[0]
			}
		}
	default:
		panic(failure{415, "قالب ناشناخته"})
	}
}
func (c *call) text(k string, max int, required bool) string {
	v := c.form[k]
	s, ok := v.(string)
	require(v == nil || ok, 422, k)
	if !strings.Contains(k, "password") {
		s = strings.TrimSpace(s)
	}
	require(utf8.RuneCountInString(s) <= max && (!required || s != ""), 422, k)
	return s
}
func integer(v any, k string, min, max int64) int64 {
	i, e := strconv.ParseInt(str(v), 10, 64)
	require(e == nil && i >= min && i <= max, 422, k)
	return i
}
func (c *call) int(k string, min, max int64) int64 { return integer(c.form[k], k, min, max) }
func boolean(v any, k string) bool {
	s := str(v)
	require(s == "true" || s == "false" || s == "0" || s == "1" || s == "on", 422, k)
	return s == "true" || s == "1" || s == "on"
}
func (c *call) boolean(k string) bool { return boolean(c.form[k], k) }
func (c *call) choice(k string, choices ...string) string {
	v := c.text(k, 40, true)
	require(slices.Contains(choices, v), 422, k)
	return v
}
func (c *call) id() int64 {
	n, e := strconv.ParseInt(c.r.PathValue("id"), 10, 64)
	require(e == nil && n > 0, 404, "یافت نشد")
	return n
}
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
func (c *call) newSession(uid any, kind string, days int) string {
	t := token()
	csrf := token()
	until := time.Now().Add(time.Duration(days) * 24 * time.Hour)
	c.exec("INSERT INTO sessions(digest,user_id,kind,csrf,expires) VALUES($1,$2,$3,$4,$5)", digest(t), uid, kind, csrf, until)
	if kind == "web" {
		http.SetCookie(c.w, &http.Cookie{Name: "noviman_session", Value: t, Path: "/", HttpOnly: true, Secure: c.s.Config.Production || c.r.TLS != nil, SameSite: http.SameSiteLaxMode, Expires: until})
		c.session = Row{"digest": digest(t), "csrf": csrf}
	}
	return t
}
func (c *call) loadSession() {
	raw, kind := "", "web"
	if c.api {
		kind = "device"
		h := c.r.Header.Get("Authorization")
		if h == "" {
			return
		}
		var ok bool
		raw, ok = strings.CutPrefix(h, "Bearer ")
		require(ok && raw != "", 401, "نشست نامعتبر")
	} else if cookie, e := c.r.Cookie("noviman_session"); e == nil {
		raw = cookie.Value
	}
	if len(raw) == 64 {
		row := c.find(`SELECT s.digest,s.csrf,s.mfa_verified,u.id,u.account_key::text AS account_key,username,email,u.role,phone,preferences,
            EXISTS(SELECT 1 FROM staff_roles WHERE user_id=u.id AND role='comments') AS comments,
            EXISTS(SELECT 1 FROM staff_roles WHERE user_id=u.id AND role='series') AS series,
            EXISTS(SELECT 1 FROM staff_roles WHERE user_id=u.id AND role='tickets') AS tickets,
            `+staffFlags+" FROM sessions s LEFT JOIN users u ON u.id=s.user_id WHERE s.digest=$1 AND s.kind=$2 AND s.expires>now()", digest(raw), kind)
		if row != nil {
			c.session = Row{"digest": row["digest"], "csrf": row["csrf"], "mfa_verified": row["mfa_verified"], "user_id": row["id"]}
			if row["id"] != nil {
				delete(row, "digest")
				delete(row, "csrf")
				delete(row, "mfa_verified")
				c.user = row
			}
		}
	}
	if c.session == nil {
		if c.api {
			panic(failure{401, "نشست نامعتبر"})
		}
		// Read-only guest pages and media never need to create a DB session.
		// A browser POST without an existing session fails CSRF validation.
		return
	}
	c.uid = num(c.session["user_id"])
	if c.uid != 0 && c.user["privileged"] == true {
		require(!c.api && c.session["mfa_verified"] == true, 401, "ورود کارکنان فقط از وب‌سایت امکان‌پذیر است")
	}
}
func (c *call) render(m Row) {
	if c.session == nil && c.r.Method == http.MethodGet {
		// Issue guest CSRF tokens only on pages that offer a form.
		switch c.name {
		case "login", "register", "novel", "chapter", "group", "groupPosts", "store":
			c.newSession(nil, "web", 1)
		}
	}
	m["csrf"] = c.session["csrf"]
	m["user"] = c.user
	m["canSeries"], m["canComments"], m["canTickets"] = c.can("series"), c.can("comments"), c.can("tickets")
	m["isStaff"] = c.staffReader()
	m["view"] = c.name
	m["path"] = c.r.URL.Path
	m["query"] = c.r.URL.Query()
	p := c.pageNumber()
	u := *c.r.URL
	q := u.Query()
	q.Set("page", strconv.Itoa(p+1))
	u.RawQuery = q.Encode()
	m["next"] = u.RequestURI()
	if p > 1 {
		q.Set("page", strconv.Itoa(p-1))
		u.RawQuery = q.Encode()
		m["prev"] = u.RequestURI()
	}
	var b bytes.Buffer
	check(c.s.views.ExecuteTemplate(&b, "layout", m))
	c.w.Header().Set("Content-Type", "text/html; charset=utf-8")
	c.w.WriteHeader(c.status)
	_, _ = b.WriteTo(c.w)
}
func (c *call) pageNumber() int {
	v := c.r.URL.Query().Get("page")
	if v == "" {
		return 1
	}
	return int(integer(v, "page", 1, 10000000))
}
func (c *call) page(stmt string, args []any, size int) Row {
	args = append(args, size+1, (c.pageNumber()-1)*size)
	rs := c.rows(stmt+fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(args)-1, len(args)), args...)
	more := len(rs) > size
	if more {
		rs = rs[:size]
	}
	return Row{"data": rs, "more": more}
}
func jsonString(v any) string { b, e := json.Marshal(v); check(e); return string(b) }
func jsonMap(v any) Row {
	m := Row{}
	if str(v) != "" {
		d := json.NewDecoder(strings.NewReader(str(v)))
		d.UseNumber()
		check(d.Decode(&m))
	}
	return m
}
