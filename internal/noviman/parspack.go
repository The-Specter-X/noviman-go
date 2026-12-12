package noviman

import (
	"crypto/md5" // Required by Parspack's Nginx secure_link protocol only.
	"encoding/base64"
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type ComicHost struct{ origin, secret string }
type panelRedirect string

var panelPath = regexp.MustCompile("^comics/[a-f0-9]{32}/[0-9]{4}[.]webp$")
var mediaDomain = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?(\.[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?)+$`)

func NewComicHost(origin, secret string) (*ComicHost, error) {
	if origin == "" && secret == "" {
		return nil, nil
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.User != nil || !mediaDomain.MatchString(u.Host) ||
		(origin != "https://"+u.Host && origin != "https://"+u.Host+"/") || strings.TrimSpace(secret) == "" || strings.ContainsAny(secret, "\r\n") {
		return nil, errors.New("set NOVIMAN_COMIC_ORIGIN to an HTTPS domain and NOVIMAN_COMIC_SECRET to its Secure Download secret")
	}
	return &ComicHost{"https://" + u.Host, secret}, nil
}

// https://docs.parspack.com/download-host/activate-secure-download/
// The protected directory is /comics/. Only a generated panel identifier
// from a published, authorized revision can be signed. Never log the result.
func (h *ComicHost) link(file, ip string, expiry int64) string {
	require(h != nil, 503, "میزبان کمیک تنظیم نشده است")
	require(panelPath.MatchString(file), 404, "تصویر نامعتبر است")
	addr, err := netip.ParseAddr(ip)
	require(err == nil && addr.Zone() == "", 503, "نشانی شبکه شناسایی نشد")
	path := "/" + file
	expires := strconv.FormatInt(expiry, 10)
	sum := md5.Sum([]byte(expires + path + addr.Unmap().String() + " " + h.secret))
	return h.origin + path + "?md5=" + base64.RawURLEncoding.EncodeToString(sum[:]) + "&expires=" + expires
}

func (c *call) panelManifest(id int64, revision any) []Row {
	panels := c.rows("SELECT id,width,height,file,remote FROM comic_segments WHERE translation_id=$1 AND revision=$2 ORDER BY position", id, revision)
	ip := c.s.Config.TrustedProxies.clientIP(c.r)
	expiry := time.Now().Add(2 * time.Minute).Unix()
	for _, p := range panels {
		if p["remote"] == true {
			host := c.s.Config.ComicHost
			require(host != nil, 503, "میزبان کمیک تنظیم نشده است")
			if c.api {
				p["url"] = host.link(str(p["file"]), ip, expiry)
			} else {
				// HTML uses same-origin lazy image routes. Issue their short-lived
				// redirects as the reader scrolls, even long after loading the page.
				hdr := c.w.Header()
				if !strings.Contains(hdr.Get("Content-Security-Policy"), "img-src") {
					hdr.Set("Content-Security-Policy", hdr.Get("Content-Security-Policy")+"; img-src 'self' "+host.origin)
				}
			}
		}
		delete(p, "remote")
		delete(p, "file")
	}
	return panels
}

func (c *call) panelRevision() any {
	t := c.admission(c.id())
	require(str(t["version"]) == c.r.PathValue("revision"), 404, "نسخهٔ نامعتبر")
	return t["version"]
}

func renewPanelLinks(c *call) any {
	var out Row
	c.atomic(func() {
		version := c.panelRevision()
		panels := c.panelManifest(c.id(), version)
		require(len(panels) > 0 && panels[0]["url"] != nil, 404, "یافت نشد")
		out = Row{"revision": version, "segments": panels}
	})
	return out
}

func segment(c *call) any {
	var panel Row
	c.atomic(func() {
		revision := c.panelRevision()
		panel = c.one("SELECT file,remote FROM comic_segments WHERE id=$1 AND translation_id=$2 AND revision=$3", c.r.PathValue("segment"), c.id(), revision)
	})
	file := str(panel["file"])
	if panel["remote"] == true {
		// Never redirect an API request carrying an Android bearer token.
		require(!c.api, 404, "یافت نشد")
		c.w.Header().Set("Referrer-Policy", "no-referrer")
		return panelRedirect(c.s.Config.ComicHost.link(file, c.s.Config.TrustedProxies.clientIP(c.r), time.Now().Add(2*time.Minute).Unix()))
	}
	return c.media("private", file)
}
