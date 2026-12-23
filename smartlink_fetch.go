package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// All outbound requests (including icons and redirects) use this transport.
// Resolve once and dial only the checked numeric address. Never inherit a
// proxy, cookies, credentials, or the user's request headers.
var excludedNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("168.63.129.16/32"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("3fff::/20"),
}

func publicLinkIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" ||
		ip.Is6() && ip.As16()[0]>>5 != 1 { // Only global 2000::/3, excluding translation prefixes.
		return false
	}
	for _, block := range excludedNetworks {
		if block.Contains(ip) {
			return false
		}
	}
	return true
}

var noPreview = errors.New("link preview unavailable")

func dialLink(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port != "80" && port != "443" {
		return nil, noPreview
	}
	// The HTTP transport can keep dialing after the request is canceled.
	// Bound DNS and all address attempts together, then TLS separately.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host+".")
	if err != nil || len(ips) == 0 {
		return nil, noPreview
	}
	for _, ip := range ips {
		if !publicLinkIP(ip) {
			return nil, noPreview
		}
	}
	d := net.Dialer{Timeout: time.Second}
	for _, ip := range ips {
		if c, err := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port)); err == nil {
			return c, nil
		}
	}
	return nil, noPreview
}

var linkTransport = &http.Transport{
	DialContext: dialLink, DisableKeepAlives: true, DisableCompression: true,
	TLSHandshakeTimeout:    2 * time.Second,
	MaxResponseHeaderBytes: 32 << 10,
}

// Never automatically follow common sign-in, invitation or signed links,
// including when a public page redirects to one.
var privateLinkPath = regexp.MustCompile(`(?i)/(reset[-_]?password|recover|invite|verify|unsubscribe|magic[-_]?link|logout)(/|$)`)
var privateLinkParam = regexp.MustCompile(`(?i)token|secret|password|signature|^sig$|auth|^code$|key|session|credential`)

func previewURL(u *url.URL, local string) bool {
	if u == nil || u.Opaque != "" || u.User != nil || u.Port() != "" ||
		(u.Scheme != "https" && u.Scheme != "http") || len(u.String()) > 2048 {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if u.Host != u.Hostname() || !strings.Contains(host, ".") || strings.HasSuffix(host, ".") || strings.Contains(host, "..") ||
		sameSiteHost(host, local) || net.ParseIP(host) != nil {
		return false
	}
	for _, c := range host {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '-') {
			return false
		}
	}
	for _, suffix := range []string{".local", ".internal", ".localhost", ".home.arpa", ".onion"} {
		if strings.HasSuffix(host, suffix) {
			return false
		}
	}
	if privateLinkPath.MatchString(u.Path) {
		return false
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return false
	}
	for name := range query {
		if privateLinkParam.MatchString(name) {
			return false
		}
	}
	return true
}

// A validator belongs to the exact URL that issued it. Never send it to
// another destination, including when a redirect changes between refreshes.
type linkResponse struct {
	body   []byte
	page   *url.URL
	status int
	header http.Header
}

func fetchLink(ctx context.Context, transport http.RoundTripper, local string, u *url.URL, icon bool, prior previewRecord) linkResponse {
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	for hops := 0; hops <= 3 && previewURL(u, local); hops++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			break
		}
		req.Header.Set("User-Agent", "MacchinaZero-LinkPreview/1.0")
		req.Header.Set("Accept", "text/html, application/xhtml+xml")
		if icon {
			req.Header.Set("Accept", "image/png, image/x-icon, image/*")
		}
		conditional := prior.Value != "" && prior.Endpoint == digest(u.String()) && (prior.ETag != "" || prior.Modified != "")
		if conditional {
			if prior.ETag != "" {
				req.Header.Set("If-None-Match", prior.ETag)
			}
			if prior.Modified != "" {
				req.Header.Set("If-Modified-Since", prior.Modified)
			}
		}
		res, err := client.Do(req)
		if err != nil {
			break
		}
		if res.StatusCode == http.StatusNotModified {
			res.Body.Close()
			if conditional {
				return linkResponse{status: res.StatusCode, page: u, header: res.Header}
			}
			break
		}
		if res.StatusCode >= 300 && res.StatusCode < 400 {
			res.Body.Close()
			next, err := res.Location()
			if err != nil || u.Scheme == "https" && next.Scheme != "https" {
				break
			}
			next.Fragment, next.RawFragment = "", ""
			u = next
			continue
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return linkResponse{status: res.StatusCode}
		}
		kind, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
		if !icon && kind != "text/html" && kind != "application/xhtml+xml" {
			break
		}
		body, err := io.ReadAll(io.LimitReader(res.Body, 128<<10))
		if err == nil {
			return linkResponse{body: body, page: u, status: 200, header: res.Header}
		}
		break
	}
	return linkResponse{}
}

// Prefer a sharing title over a browser tab title. Ignore markup after the
// head, including any suggested redirects, scripts or embedded media.
func linkHead(body []byte) (string, string) {
	z := html.NewTokenizer(bytes.NewReader(body))
	var og, twitter, title, icon, touch string
scan:
	for {
		switch z.Next() {
		case html.ErrorToken:
			break scan
		case html.EndTagToken:
			if name, _ := z.TagName(); string(name) == "head" {
				break scan
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			switch t.Data {
			case "body":
				break scan
			case "title":
				if title == "" && z.Next() == html.TextToken {
					title = string(z.Text())
				}
			case "meta", "link":
				var key, value, rel, href string
				for _, a := range t.Attr {
					switch a.Key {
					case "name", "property":
						key = strings.ToLower(a.Val)
					case "content":
						value = strings.TrimSpace(a.Val)
					case "rel":
						rel = strings.ToLower(a.Val)
					case "href":
						href = strings.TrimSpace(a.Val)
					}
				}
				if t.Data == "meta" {
					if key == "og:title" && og == "" {
						og = value
					} else if key == "twitter:title" && twitter == "" {
						twitter = value
					}
				} else if href != "" && len(href) <= 2048 && !strings.HasSuffix(strings.ToLower(href), ".svg") {
					for _, r := range strings.Fields(rel) {
						if r == "icon" && (icon == "" || strings.HasSuffix(href, ".png")) {
							icon = href
						} else if r == "apple-touch-icon" && touch == "" {
							touch = href
						}
					}
				}
			}
		}
	}
	// Prefer a declared PNG (including the touch icon) to a legacy ICO.
	if touch != "" && (icon == "" || strings.HasSuffix(strings.ToLower(icon), ".ico")) {
		icon = touch
	}
	for _, candidate := range []string{og, twitter, title} {
		s := strings.Join(strings.Fields(candidate), " ")
		if utf8.RuneCountInString(s) > 120 {
			s = string([]rune(s)[:119]) + "…"
		}
		if validText(s, 120) {
			return s, icon
		}
	}
	return "", ""
}

// ICO files usually contain PNGs or uncompressed 32-bit Windows bitmaps.
// Limit the directory walk and accept only those two encodings.
func icoImage(data []byte) image.Image {
	le := binary.LittleEndian
	if len(data) < 6 || le.Uint32(data) != 65536 {
		return nil
	}
	for i := 0; i < min(int(le.Uint16(data[4:])), 32) && 22+16*i <= len(data); i++ {
		entry := data[6+16*i:]
		offset, size := int64(le.Uint32(entry[12:])), int64(le.Uint32(entry[8:]))
		if offset+size > int64(len(data)) || size < 40 {
			continue
		}
		b := data[offset : offset+size]
		if le.Uint32(b) != 40 {
			if img := rasterIcon(b); img != nil {
				return img
			}
			continue
		}
		n := int(le.Uint32(b[4:]))
		if n < 1 || n > 256 || le.Uint32(b[8:]) != uint32(2*n) || le.Uint16(b[14:]) != 32 ||
			le.Uint32(b[16:]) != 0 || len(b) < 40+4*n*n {
			continue
		}
		img := image.NewNRGBA(image.Rect(0, 0, n, n))
		for y := range n {
			for x := range n {
				src := b[40+4*((n-y-1)*n+x):]
				dst := img.Pix[4*(y*n+x):]
				dst[0], dst[1], dst[2], dst[3] = src[2], src[1], src[0], src[3]
			}
		}
		return img
	}
	return nil
}

func rasterIcon(data []byte) image.Image {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 512 || cfg.Height > 512 {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return img
}

// Never forward original bytes, metadata, or active image formats.
func linkIcon(data []byte) string {
	img := rasterIcon(data)
	if img == nil {
		img = icoImage(data)
	}
	if img == nil {
		return ""
	}
	dst := image.NewRGBA(image.Rect(0, 0, 16, 16))
	bounds := img.Bounds()
	for y := range 16 {
		for x := range 16 {
			dst.Set(x, y, img.At(bounds.Min.X+(2*x+1)*bounds.Dx()/32, bounds.Min.Y+(2*y+1)*bounds.Dy()/32))
		}
	}
	var out bytes.Buffer
	if png.Encode(&out, dst) != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(out.Bytes())
}
